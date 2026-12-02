package hub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/update"
	installupgrade "github.com/nwverse/persona/server/internal/upgrade"
)

func committedHubPending(t *testing.T, h *Hub, online []string) update.Pending {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "personad")
	state := installState(h.upd.dir)
	candidate := installupgrade.NewCandidateID()
	intent, err := installupgrade.NewSwitchIntent(candidate, state.BackupPath(candidate, time.Now()), []string{"hub"}, []string{bin + ".prev"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := state.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.MarkMayCommit(id); err != nil {
		t.Fatal(err)
	}
	if err := state.RecordCommitted(id); err != nil {
		t.Fatal(err)
	}
	pending := update.Pending{FromVersion: "v1-202611021500", ToVersion: h.version, ToBuild: 202611021700, Started: time.Now(),
		Target: bin, Prev: bin + ".prev", Online: online, ControlledAttempt: id.String(), ControlledReady: true}
	path := update.PendingPath(h.upd.dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := update.Save(path, pending); err != nil {
		t.Fatal(err)
	}
	h.upd.confirmed = false
	return pending
}

func TestControlledHubConfirmsWhileExternalNodeIsOffline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHub(t)
		h.byID["box"] = newMachine(h, MachineConfig{ID: "box", Name: "Box", Kind: "ssh"})
		h.bus.current = map[string]*busConn{busAssistant: {presence: busPresence{Version: h.version}}}
		p := committedHubPending(t, h, []string{"box"})
		if missing := h.upd.offline(p.Online); len(missing) != 1 {
			t.Fatalf("offline Nodes = %v, want the sleeping Node in diagnostics", missing)
		}
		h.upd.confirm(t.Context(), p)
		if !h.upd.view().Confirmed {
			t.Fatal("controlled confirmation waited for a sleeping Node")
		}
		if _, err := os.Stat(update.PendingPath(h.upd.dir)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Hub pending marker remained: %v", err)
		}
	})
}

func TestControlledHubWaitsForBuiltinManagerWithoutAnyNodes(t *testing.T) {
	for _, mode := range []string{AssistantModeChild, AssistantModeService} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newTestHub(t)
				h.cfg.Assistant.Mode = mode
				p := committedHubPending(t, h, nil)
				h.upd.confirmIn = time.Second
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan struct{})
				go func() {
					defer close(done)
					h.upd.confirm(ctx, p)
				}()
				synctest.Wait()
				if h.upd.view().Confirmed {
					t.Fatal("confirmed without a built-in Manager")
				}
				h.bus.mu.Lock()
				h.bus.current = map[string]*busConn{busAssistant: {presence: busPresence{Version: p.FromVersion}}}
				h.bus.mu.Unlock()
				timer := time.NewTimer(3 * time.Second)
				defer timer.Stop()
				<-timer.C
				synctest.Wait()
				if h.upd.view().Confirmed {
					t.Fatal("confirmed with the previous built-in Manager")
				}
				status, err := installState(h.upd.dir).Inspect()
				if err != nil || status.Phase() != installupgrade.Committed() {
					t.Fatalf("slow Manager changed commit state: %s, %v", status.Phase(), err)
				}
				h.bus.mu.Lock()
				h.bus.current[busAssistant].presence.Version = p.ToVersion
				h.bus.mu.Unlock()
				<-done
				if !h.upd.view().Confirmed {
					t.Fatal("committed Hub did not confirm after its Manager became ready")
				}
			})
		})
	}
}
