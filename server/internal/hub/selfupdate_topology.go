package hub

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/anmitsu/go-shlex"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hubedge"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/operations/backup"
	"github.com/nwverse/persona/server/internal/proto"
	installupgrade "github.com/nwverse/persona/server/internal/upgrade"
)

type topologyProbes struct {
	split     func() bool
	edge      func() bool
	exclusive func() bool
	dump      func() bool
	restore   func() bool
	space     func() bool
}

func checkControlledTopology(matches bool, p topologyProbes) string {
	switch {
	case !matches:
		return ""
	case !p.split():
		return "upgrade_split_database"
	case !p.edge():
		return "upgrade_restart_edge"
	case !p.exclusive():
		return "upgrade_split_node"
	case !p.dump():
		return "upgrade_install_pg_dump"
	case !p.restore():
		return "upgrade_restore_permission"
	case !p.space():
		return "upgrade_backup_space"
	default:
		return ""
	}
}

func topologyFinding(reason string) proto.HubUpgradeCheck {
	code, action := proto.HubUpgradeCodeTopologyUnsupported, proto.HubUpgradeNextStepReviewConfiguration
	switch reason {
	case "upgrade_restart_edge":
		action = proto.HubUpgradeNextStepReviewUpdate
	case "upgrade_install_pg_dump", "upgrade_restore_permission", "upgrade_backup_space":
		code, action = proto.HubUpgradeCodeBackupUnavailable, proto.HubUpgradeNextStepCheckBackup
	case "upgrade_database":
		code, action = proto.HubUpgradeCodeDatabaseIncompatible, proto.HubUpgradeNextStepReviewUpdate
	case "upgrade_controlled_runner":
		code, action = proto.HubUpgradeCodeCheckRequired, proto.HubUpgradeNextStepReviewUpdate
	}
	return proto.HubUpgradeCheck{Category: proto.HubUpgradeCategoryDb, Severity: proto.HubUpgradeSeverityBlocking,
		Code: code, NextStep: action, Affected: []proto.HubUpgradeAffected{proto.HubUpgradeAffectedHubDatabase}}
}

func (u *updater) breakingTopology(ctx context.Context, policy installupgrade.HubPolicy) (installupgrade.CutoverPlan, string) {
	hubFrom, managerFrom := policy.MigrationGenerations()
	var plan installupgrade.CutoverPlan
	if hubFrom == 0 && managerFrom == 0 {
		return plan, ""
	}
	cfg := u.h.cfg
	if cfg == nil {
		return plan, "upgrade_database"
	}
	hub, ok := u.h.store.(*db.DB)
	if !ok {
		var err error
		hub, err = db.Attach(ctx, cfg.DatabaseURL, db.HubSet)
		if err != nil {
			return plan, "upgrade_database"
		}
		defer hub.Close()
	}
	if hubFrom != 0 {
		if err := plan.Select(ctx, hub, db.HubMigrationTrack(), hubFrom); err != nil {
			return plan, "upgrade_database"
		}
	}
	builtin := cfg.Assistant.StartsBuiltin() || cfg.Assistant.ServiceBound()
	target := func(part string) (backup.Target, error) { return controlledDatabaseTarget(cfg, part) }
	split := false
	if builtin && (!plan.Empty() || managerFrom != 0) {
		if manager, err := target("manager"); err == nil {
			d, err := db.Attach(ctx, manager.URL, db.ManagerSet)
			if err != nil {
				return plan, "upgrade_database"
			}
			defer d.Close()
			split = installupgrade.VerifySplitManager(ctx, hub, d) == nil
			if managerFrom != 0 && split {
				if err := plan.Select(ctx, d, db.ManagerMigrationTrack(), managerFrom); err != nil {
					return plan, "upgrade_database"
				}
			}
		}
		if !split {
			return plan, "upgrade_split_database"
		}
	} else if cfg.Assistant.External && !plan.Empty() {
		// A Hub with a remote Manager can still have the obsolete tables from a completed move.
		hasData, err := hub.HasManagerData(ctx)
		if err != nil {
			return plan, "upgrade_database"
		}
		_, out, err := hub.ManagerMovePeers(ctx)
		split = err == nil && (!hasData || out != "")
	}
	var budget int64
	reason := checkControlledTopology(!plan.Empty(), topologyProbes{
		split: func() bool { return split },
		edge: func() bool {
			if u.h.slot == nil {
				return true
			}
			status, err := hubedge.Status(ControlPath())
			return err == nil && status.RecoveryGate && status.Controlled
		},
		exclusive: func() bool {
			binary, err := u.target()
			return err == nil && exclusiveHubProgram(ctx, u.services, binary)
		},
		dump: func() bool {
			_, err := exec.LookPath("pg_dump")
			return err == nil
		},
		restore: func() bool {
			if backup.CheckControlledClients() != nil {
				return false
			}
			var targets []backup.Target
			for _, part := range plan.Parts() {
				database, err := target(part)
				if err != nil {
					return false
				}
				targets = append(targets, database)
			}
			var err error
			budget, err = backup.ControlledRestoreBudget(ctx, targets...)
			return err == nil
		},
		space: func() bool {
			return backup.ControlledBackupSpace(installState(u.dir).BackupRoot(), budget)
		},
	})
	return plan, reason
}

func controlledDatabaseTarget(cfg *Config, part string) (backup.Target, error) {
	switch part {
	case "hub":
		return backup.ControlledTarget(part, cfg.DatabaseURL)
	case "manager":
		own := managerconf.ReadOwnDatabase(cfg.dir)
		if own.Moved.IsZero() {
			return backup.Target{}, errors.New("the built-in manager has no active database of its own")
		}
		database, err := ownManagerDatabaseURL(cfg.DatabaseURL, own)
		if err != nil {
			return backup.Target{}, err
		}
		return backup.ControlledTarget(part, database)
	}
	return backup.Target{}, errors.New("unknown controlled database track")
}

func ownManagerDatabaseURL(hubURL string, own managerconf.OwnDatabase) (string, error) {
	if own.Name != "" {
		return db.WithDatabase(hubURL, own.Name)
	}
	if own.URL == "" {
		return "", errors.New("the built-in manager database address is missing")
	}
	return own.URL, nil
}

func exclusiveHubProgram(ctx context.Context, services serviceFinder, target string) bool {
	target = resolvedPath(target)
	for _, scope := range services.scopes {
		for name, unit := range scope.units() {
			for _, start := range unitExecStarts(unit.path, unit.dropins) {
				if resolvedPath(execProgram(start, services.home)) != target {
					continue
				}
				args, err := shlex.Split(strings.TrimLeft(start, "-@:+!"), true)
				if (err != nil || len(args) > 1 && args[1] == "node") && services.counts(scope.user, name) {
					return false
				}
			}
		}
	}
	for _, dir := range services.plists {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".plist" {
				continue
			}
			job, ok := readLaunchdJob(filepath.Join(dir, entry.Name()))
			if ok && !job.disabled && len(job.args) > 1 && job.args[1] == "node" &&
				resolvedPath(homePath(job.args[0], services.home)) == target {
				return false
			}
		}
	}
	switch runtime.GOOS {
	case "linux":
		return noLinuxNodeShares(target)
	case "darwin":
		out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "args=").Output()
		if err != nil {
			return false
		}
		node := target + " node"
		for line := range strings.SplitSeq(string(out), "\n") {
			if line == node || strings.HasPrefix(line, node+" ") {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func noLinuxNodeShares(target string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		base := filepath.Join("/proc", entry.Name())
		exe, err := os.Readlink(filepath.Join(base, "exe"))
		if err != nil || strings.TrimSuffix(exe, " (deleted)") != target {
			continue
		}
		args, err := os.ReadFile(filepath.Join(base, "cmdline"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
		fields := bytes.SplitN(args, []byte{0}, 3)
		if len(fields) > 1 && string(fields[1]) == "node" {
			return false
		}
	}
	return true
}
