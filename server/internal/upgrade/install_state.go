package upgrade

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/secretkey"
)

const (
	installStateDir = "controlled-upgrade"
	attemptFile     = "attempt.json"
	diagnosticFile  = "recovery.json"
	installFormat   = 1
)

// CandidateID identifies one selected artifact from one update source. Allocate a new one when either changes.
type CandidateID struct{ id string }

// AttemptID identifies one installation attempt. The state store allocates it when accepting the switch intent.
type AttemptID struct{ id string }

func NewCandidateID() CandidateID     { return CandidateID{newInstallID()} }
func (id CandidateID) String() string { return id.id }
func (id AttemptID) String() string   { return id.id }

// ParseAttemptID reads an ID from the installer's own pending switch record.
func ParseAttemptID(text string) (AttemptID, error) {
	if !validInstallID(text) {
		return AttemptID{}, errors.New("invalid controlled upgrade attempt ID")
	}
	return AttemptID{text}, nil
}

func newInstallID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func validInstallID(id string) bool {
	return len(id) == 32 && strings.IndexFunc(id, func(c rune) bool {
		return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f')
	}) == -1
}

// InstallPhase describes the current durable switch. RecoveryBlocked is the verdict on an unreadable record.
type InstallPhase struct{ name string }

const (
	noAttempt       = ""
	prepared        = "prepared"
	quiesced        = "quiesced"
	rollingBack     = "rolling_back"
	mayCommit       = "may_commit"
	committed       = "committed"
	commitUnknown   = "commit_unknown"
	recoveryBlocked = "recovery_blocked"
	resolved        = "resolved"
)

func NoAttempt() InstallPhase         { return InstallPhase{noAttempt} }
func Prepared() InstallPhase          { return InstallPhase{prepared} }
func Quiesced() InstallPhase          { return InstallPhase{quiesced} }
func RollingBack() InstallPhase       { return InstallPhase{rollingBack} }
func MayCommit() InstallPhase         { return InstallPhase{mayCommit} }
func Committed() InstallPhase         { return InstallPhase{committed} }
func CommitUnknown() InstallPhase     { return InstallPhase{commitUnknown} }
func RecoveryBlocked() InstallPhase   { return InstallPhase{recoveryBlocked} }
func (p InstallPhase) String() string { return p.name }

type RollbackVerdict struct{ kind uint8 }

func RollbackBlocked() RollbackVerdict         { return RollbackVerdict{} }
func OrdinaryRollback() RollbackVerdict        { return RollbackVerdict{1} }
func PreviousProgramRollback() RollbackVerdict { return RollbackVerdict{2} }

// SwitchIntent describes the material the installer retained before beginning a controlled switch.
// Database labels and paths are local recovery data.
type SwitchIntent struct {
	material installMaterial
}

func NewSwitchIntent(candidate CandidateID, backup string, databases, previousPrograms []string) (SwitchIntent, error) {
	m := installMaterial{Candidate: candidate.id, Backup: backup, Databases: slices.Clone(databases), PreviousPrograms: slices.Clone(previousPrograms)}
	if err := m.validate(); err != nil {
		return SwitchIntent{}, err
	}
	return SwitchIntent{m}, nil
}

func (i SwitchIntent) CandidateID() CandidateID { return CandidateID{i.material.Candidate} }

// WithCutover binds the old process's database selection to the one candidate that may carry it out.
func (i SwitchIntent) WithCutover(plan CutoverPlan, build int64) SwitchIntent {
	i.material.Changes, i.material.Build = slices.Clone(plan.changes), build
	return i
}

func (i SwitchIntent) Cutover() CutoverPlan { return CutoverPlan{slices.Clone(i.material.Changes)} }

func (i SwitchIntent) IsCutoverBuild(build int64) bool {
	return i.material.Build > 0 && i.material.Build == build
}

// RecoveryMaterial is the local backup location, affected database labels and saved previous program paths.
func (i SwitchIntent) RecoveryMaterial() (string, []string, []string) {
	return i.material.Backup, slices.Clone(i.material.Databases), slices.Clone(i.material.PreviousPrograms)
}

type installMaterial struct {
	Candidate        string           `json:"candidate_id"`
	Backup           string           `json:"backup"`
	Databases        []string         `json:"databases"`
	PreviousPrograms []string         `json:"previous_programs"`
	Changes          []databaseChange `json:"cutover,omitempty"`
	Build            int64            `json:"candidate_build,omitempty"`
	Manager          *managerProgram  `json:"standalone_manager,omitempty"`
}

func (m installMaterial) validate() error {
	if !validInstallID(m.Candidate) || !filepath.IsAbs(m.Backup) || len(m.Databases) == 0 || len(m.PreviousPrograms) == 0 {
		return errors.New("switch intent requires a candidate ID, absolute backup path, database labels and previous program paths")
	}
	for _, db := range m.Databases {
		if strings.TrimSpace(db) == "" {
			return errors.New("switch intent requires nonempty database labels")
		}
	}
	for _, path := range m.PreviousPrograms {
		if !filepath.IsAbs(path) {
			return errors.New("switch intent requires absolute previous program paths")
		}
	}
	if len(m.Changes) != 0 && m.Build <= 0 {
		return errors.New("a database cutover must name the candidate build")
	}
	if m.Manager != nil && (len(m.Changes) != 1 || m.Changes[0].Part != "manager" || !m.Manager.valid()) {
		return errors.New("invalid standalone Manager cutover")
	}
	return nil
}

type installRecord struct {
	Version   int    `json:"version"`
	AttemptID string `json:"attempt_id"`
	Phase     string `json:"phase"`
	installMaterial
}

// InstallStatus is a snapshot for startup and inspection. ClaimRollback reserves the right to actually roll back.
type InstallStatus struct {
	record          installRecord
	resolvedAttempt AttemptID
}

func (s InstallStatus) AttemptID() AttemptID     { return AttemptID{s.record.AttemptID} }
func (s InstallStatus) CandidateID() CandidateID { return CandidateID{s.record.Candidate} }
func (s InstallStatus) Phase() InstallPhase      { return InstallPhase{s.record.Phase} }
func (s InstallStatus) Intent() SwitchIntent     { return SwitchIntent{s.record.installMaterial} }

// Resolved identifies the retired attempt without treating it as active.
func (s InstallStatus) Resolved(id AttemptID) bool {
	return id != (AttemptID{}) && s.resolvedAttempt == id
}

// InstallState is the pre-database-open journal for one installation. Hub and its built-in Manager use the
// same install home. A standalone Manager uses its own. Every writer takes the same on-disk directory lock.
type InstallState struct {
	home string
	dir  string
	lang i18n.Lang
}

func InstallStateAt(home string) InstallState {
	return InstallState{home, filepath.Join(home, installStateDir), i18n.En}
}

// InLanguage sets the recovery checklist language from configuration available before database startup.
func (s InstallState) InLanguage(lang i18n.Lang) InstallState {
	if i18n.Valid(lang) {
		s.lang = lang
	}
	return s
}

func (s InstallState) path(name string) string { return filepath.Join(s.dir, name) }

// DiagnosticPath names the private recovery checklist on the hub or manager machine.
func (s InstallState) DiagnosticPath() string { return s.path(diagnosticFile) }

var (
	ErrInstallState      = errors.New("controlled upgrade requires local recovery")
	ErrInstallTransition = errors.New("controlled upgrade attempt or phase no longer matches")
)

// Inspect reconstructs the attempt from disk. If the record is unreadable, the phase is RecoveryBlocked
// and the error provides the local diagnosis.
func (s InstallState) Inspect() (InstallStatus, error) {
	unlock, err := s.lock(false)
	if err != nil {
		return blockedInstallStatus(), err
	}
	if unlock == nil {
		return InstallStatus{}, nil
	}
	defer unlock()
	r, err := s.loadLocked()
	if err != nil {
		return blockedInstallStatus(), err
	}
	if r.Phase == resolved {
		return InstallStatus{resolvedAttempt: AttemptID{r.AttemptID}}, nil
	}
	return InstallStatus{record: r}, nil
}

func blockedInstallStatus() InstallStatus {
	return InstallStatus{record: installRecord{Phase: recoveryBlocked}}
}

// Begin records the intended switch before any candidate can acquire commit permission.
func (s InstallState) Begin(intent SwitchIntent) (AttemptID, error) {
	return s.begin(intent, nil)
}

// BeginCutover binds the supervisor's pending record before publishing the switch intent. The installer may
// replace its programs only after this succeeds. A crash before the intent leaves the previous programs in place.
func (s InstallState) BeginCutover(intent SwitchIntent, savePending func(AttemptID) error) (AttemptID, error) {
	return s.begin(intent, savePending)
}

func (s InstallState) begin(intent SwitchIntent, savePending func(AttemptID) error) (AttemptID, error) {
	if err := intent.material.validate(); err != nil {
		return AttemptID{}, err
	}
	unlock, err := s.lock(true)
	if err != nil {
		return AttemptID{}, err
	}
	defer unlock()
	if r, err := s.loadLocked(); err != nil {
		return AttemptID{}, err
	} else if r.Phase != noAttempt && r.Phase != resolved {
		return AttemptID{}, ErrInstallTransition
	}
	r := installRecord{installFormat, newInstallID(), prepared, intent.material}
	if savePending != nil {
		if err := savePending(AttemptID{r.AttemptID}); err != nil {
			return AttemptID{}, err
		}
	}
	// Persist the intent before its diagnostic projection. A cut before the intent leaves no attempt.
	if err := s.savePhase(r, prepared); err != nil {
		return AttemptID{}, err
	}
	return AttemptID{r.AttemptID}, nil
}

// ClaimRollback durably excludes commit for this attempt before the caller restores the previous program.
// Repeating the same claim resumes pre-commit rollback after a crash. A caller holding a stale ID gets no grant.
func (s InstallState) ClaimRollback(expected AttemptID) (RollbackVerdict, error) {
	return s.claimRollback(expected, nil)
}

func (s InstallState) claimRollback(expected AttemptID, restore func() error) (RollbackVerdict, error) {
	unlock, err := s.lock(false)
	if err != nil {
		return RollbackBlocked(), err
	}
	var r installRecord
	if unlock != nil {
		defer func() {
			if unlock != nil {
				unlock()
			}
		}()
		if r, err = s.loadLocked(); err != nil {
			return RollbackBlocked(), err
		}
		if r.Phase == resolved {
			r = installRecord{}
		}
	}
	if expected.id != r.AttemptID {
		return RollbackBlocked(), ErrInstallTransition
	}
	var verdict RollbackVerdict
	switch r.Phase {
	case noAttempt:
		verdict = OrdinaryRollback()
	case prepared, quiesced:
		r.Phase = rollingBack
		if err := s.saveAttempt(r); err != nil {
			return RollbackBlocked(), err
		}
		verdict = PreviousProgramRollback()
	case rollingBack:
		verdict = PreviousProgramRollback()
	default:
		return RollbackBlocked(), nil
	}
	if restore == nil {
		return verdict, nil
	}
	if verdict == OrdinaryRollback() && unlock != nil {
		unlock()
		unlock = nil
	}
	if err := restore(); err != nil {
		return verdict, err
	}
	if verdict == PreviousProgramRollback() {
		return verdict, s.savePhase(r, resolved)
	}
	return verdict, nil
}

// RollbackPrograms claims the rollback before replacing any program. A failed restore keeps the claim and
// the recovery material so the same attempt can resume it.
func (s InstallState) RollbackPrograms(expected string, restore func() error) error {
	var id AttemptID
	if expected != "" {
		var err error
		id, err = ParseAttemptID(expected)
		if err != nil {
			return ErrInstallState
		}
	}
	// Keep the claim locked until the programs have been restored. Concurrent supervisors can never rewrite
	// the same program preimages or retire the same attempt underneath each other.
	verdict, err := s.claimRollback(id, restore)
	if verdict == RollbackBlocked() {
		return errors.Join(ErrInstallState, err)
	}
	return err
}

// MarkMayCommit grants commit permission exactly once, after the marker and its recovery checklist are durable.
// Every error means the caller must refrain from starting the database transaction.
func (s InstallState) MarkMayCommit(id AttemptID) error {
	return s.transition(id, mayCommit, prepared)
}

// MarkQuiesced records that the previous process finished its shutdown writes and closed its database.
func (s InstallState) MarkQuiesced(id AttemptID) error {
	return s.transition(id, quiesced, prepared)
}

func (s InstallState) markCutoverMayCommit(id AttemptID) error {
	return s.transition(id, mayCommit, quiesced)
}

// RecordCommitted records proof that the controlled database work committed.
func (s InstallState) RecordCommitted(id AttemptID) error {
	return s.transition(id, committed, mayCommit, commitUnknown, committed)
}

// RecordCommitUnknown retains the rollback fence when the database outcome could not be proved.
func (s InstallState) RecordCommitUnknown(id AttemptID) error {
	return s.transition(id, commitUnknown, mayCommit, commitUnknown)
}

// RecordManagerStartupFailure retains a committed Manager attempt that could not be confirmed by its supervisor.
func (s InstallState) RecordManagerStartupFailure(id AttemptID) error {
	return s.transition(id, recoveryBlocked, committed)
}

// Resolve retires an attempt after the installer confirms that the compatible program is serving, or after it
// confirms the completion of a claimed pre-commit rollback. Evidence for either belongs to the installation entry point.
func (s InstallState) Resolve(id AttemptID) error {
	return s.transition(id, resolved, committed, rollingBack)
}

func (s InstallState) transition(id AttemptID, next string, allowed ...string) error {
	unlock, err := s.lock(false)
	if err != nil {
		return err
	}
	if unlock == nil {
		return ErrInstallTransition
	}
	defer unlock()
	r, err := s.loadLocked()
	if err != nil {
		return err
	}
	if id.id == "" || id.id != r.AttemptID || !slices.Contains(allowed, r.Phase) {
		return ErrInstallTransition
	}
	if (next == quiesced && len(r.Changes) == 0) || (next == mayCommit && len(r.Changes) != 0 && r.Phase != quiesced) {
		return ErrInstallTransition
	}
	if next == recoveryBlocked && r.Manager == nil {
		return ErrInstallTransition
	}
	return s.savePhase(r, next)
}

func (s InstallState) savePhase(r installRecord, next string) error {
	r.Phase = next
	if err := s.saveAttempt(r); err != nil {
		return err
	}
	return s.saveDiagnostic(r, recoveryReason(next))
}

func recoveryReason(phase string) string {
	switch phase {
	case mayCommit:
		return "may_commit"
	case committed:
		return "committed"
	case commitUnknown:
		return "commit_unknown"
	case recoveryBlocked:
		return "manager_startup_failed"
	default:
		return ""
	}
}

func (s InstallState) lock(create bool) (func(), error) {
	if create {
		if err := os.Mkdir(s.dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		// Sync the installation directory as well, so the journal directory survives a power cut.
		if err := secretkey.SyncDir(s.home); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(s.dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%w: cannot open journal directory %q: %v", ErrInstallState, s.dir, err)
	}
	unlock, err := managerconf.LockDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("%w: lock journal: %v", ErrInstallState, err)
	}
	return unlock, nil
}

func (s InstallState) loadLocked() (installRecord, error) {
	var r installRecord
	err := readInstallJSON(s.path(attemptFile), &r)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if _, err := os.Lstat(s.DiagnosticPath()); errors.Is(err, os.ErrNotExist) {
			return installRecord{}, nil
		}
	case err == nil:
		if r.Version == installFormat && validInstallID(r.AttemptID) && r.installMaterial.validate() == nil {
			switch r.Phase {
			case resolved, prepared, quiesced, rollingBack:
				return r, nil
			case mayCommit, committed, commitUnknown, recoveryBlocked:
				// The process may have stopped after writing the authoritative phase and before updating the checklist.
				var d installDiagnostic
				reason := recoveryReason(r.Phase)
				if err := readInstallJSON(s.DiagnosticPath(), &d); err == nil && d.Version == r.Version &&
					d.AttemptID == r.AttemptID && d.Phase == r.Phase && d.Reason == reason &&
					d.installMaterial.validate() == nil && len(d.NextSteps) != 0 {
					return r, nil
				}
				return r, s.saveDiagnostic(r, reason)
			}
		}
		err = errors.New("unknown or invalid attempt format")
	}
	// Preserve the material from the separately written checklist when only the attempt record is unreadable.
	var previous installDiagnostic
	_ = readInstallJSON(s.DiagnosticPath(), &previous)
	previous.Version, previous.Phase = installFormat, recoveryBlocked
	return installRecord{}, errors.Join(
		fmt.Errorf("%w: %s: %v (see %s)", ErrInstallState, s.path(attemptFile), err, s.DiagnosticPath()),
		s.saveDiagnostic(previous.installRecord, "invalid_attempt"),
	)
}

func (s InstallState) saveAttempt(r installRecord) error {
	return writeInstallJSON(s.path(attemptFile), r)
}

type installDiagnostic struct {
	installRecord
	Reason    string   `json:"block_reason,omitempty"`
	NextSteps []string `json:"next_steps"`
}

func (s InstallState) saveDiagnostic(r installRecord, reason string) error {
	d := installDiagnostic{r, reason, []string{
		i18n.T(s.lang, "upgrade-recovery.preserve"),
		i18n.T(s.lang, "upgrade-recovery.verify"),
		i18n.T(s.lang, "upgrade-recovery.restore"),
		i18n.T(s.lang, "upgrade-recovery.locate"),
	}}
	return writeInstallJSON(s.DiagnosticPath(), d)
}

func readInstallJSON(path string, v any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("installation record is not a regular file")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeInstallJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := managerconf.WriteFileAtomic(path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return secretkey.SyncDir(filepath.Dir(path))
}
