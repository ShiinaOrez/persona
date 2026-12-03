package assistant

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// parkWatch is the requested observation; defaults are fixed on admission.
type parkWatch struct {
	Machine  string `json:"machine"`
	Command  string `json:"command"`
	Interval int    `json:"interval_s,omitempty"`
	Timeout  int    `json:"timeout_s,omitempty"`
	Trigger  string `json:"trigger"`
	ExitCode int    `json:"exit_code,omitempty"`
	Match    string `json:"match,omitempty"`
	Risk     string `json:"risk,omitempty"`
}

type parkWatchObservation struct {
	Baseline    string                              `json:"baseline,omitempty"`
	CheckedAt   time.Time                           `json:"checked_at,omitzero"`
	Result      proto.RoutineCheckResult            `json:"result"`
	Failure     *assistantwire.TodoWaitWatchFailure `json:"failure,omitempty"`
	Failures    int                                 `json:"failures,omitempty"`
	FailureTold bool                                `json:"failure_told,omitempty"`
	Hit         bool                                `json:"hit,omitempty"`
}

var errInvalidWatchResult = errors.New("node returned an invalid observation or execution failure")
var errWatchUnavailable = errors.New("computer is offline or does not support command watches")

// Older observations stored a string error. Only storage reads accept that shape;
// new writes and public projections always use the typed failure.
func (o *parkWatchObservation) UnmarshalJSON(data []byte) error {
	type stored parkWatchObservation
	var next stored
	legacy := struct {
		*stored
		LegacyError string `json:"error"`
	}{stored: &next}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return err
	}
	if next.Failure == nil && legacy.LegacyError != "" {
		next.Failure = &assistantwire.TodoWaitWatchFailure{Code: assistantwire.TodoWaitWatchFailureCodeExecutionFailed, Message: legacy.LegacyError}
	}
	*o = parkWatchObservation(next)
	return nil
}

func (o parkWatchObservation) failureMessage() string {
	if o.Failure == nil {
		return ""
	}
	return o.Failure.Message
}

type parkWatchStore interface {
	PutParkWatch(context.Context, db.ParkWatchRow) error
	ClaimParkWatches(context.Context, time.Time) ([]db.ParkWatchRow, error)
	FinishParkWatch(context.Context, db.ParkWatchRow) (bool, error)
	ParkWatchApproved(context.Context, string, string) (bool, error)
	ApproveParkWatch(context.Context, string, string, string, time.Time) error
	ControlParkWatch(context.Context, string, time.Time, bool, time.Time) (bool, error)
}

func readParkWatch(w *parkWatch) error {
	if w == nil {
		return errors.New("evidence.watch is required")
	}
	if w.Interval == 0 {
		w.Interval = 300
	}
	if w.Timeout == 0 {
		w.Timeout = 30
	}
	if strings.TrimSpace(w.Machine) == "" || strings.TrimSpace(w.Command) == "" || len(w.Command) > 4096 || strings.ContainsRune(w.Command, 0) {
		return errors.New("watch requires a computer and a command of at most 4096 bytes")
	}
	if w.Interval < 60 || w.Interval > 30*24*60*60 || w.Timeout < 1 || w.Timeout > 120 {
		return errors.New("watch interval must be at least 60 seconds and timeout between 1 and 120 seconds")
	}
	switch w.Trigger {
	case "exit_code":
		if w.ExitCode < 0 || w.ExitCode > 1 {
			return errors.New("watch exit_code must be 0 or 1; other statuses are execution failures")
		}
	case "changed":
	case "match":
		if w.Match == "" || len(w.Match) > 2048 {
			return errors.New("watch match requires a literal of at most 2048 bytes")
		}
	default:
		return errors.New("watch trigger must be exit_code, changed or match")
	}
	risk, reason := classifyParkWatchCommand(w.Command)
	w.Risk = risk
	if risk == "forbidden" {
		return fmt.Errorf("watch command refused: %s", reason)
	}
	return nil
}

func (s *Service) approveParkWatch(ctx context.Context, self string, w *parkWatch) error {
	s.parkWatchApprovedRisk(w)
	st, ok := s.store().(parkWatchStore)
	if !ok {
		return errors.New("watch requires durable storage")
	}
	if w.Risk == "low" {
		return nil
	}
	approved, err := st.ParkWatchApproved(ctx, w.Machine, w.Command)
	if err != nil || approved {
		return err
	}
	input, _ := json.Marshal(parkWatchPermission{Machine: w.Machine, Command: w.Command, WhyOwner: whyPriority})
	owner := self
	machine := s.conversationMachine(ctx, owner, "")
	if owner == "" || machine == "" {
		return errors.New("watch approval has no reachable supervisor; not parked")
	}
	s.loadAskLater(ctx)
	s.questions.mu.Lock()
	pending := ""
	for id, q := range s.questions.m {
		if q.later && q.ix.ToolName == "park_watch" && q.ix.SessionID == owner && string(q.ix.ToolInput) == string(input) && time.Now().Before(q.ix.ExpiresAt) {
			pending = id
			break
		}
	}
	s.questions.mu.Unlock()
	if pending != "" {
		return fmt.Errorf("watch pending approval %s in supervisor conversation %s; not parked; retry after approval", pending, owner)
	}
	id := "ix_" + randomHex(6)
	now := time.Now().UTC()
	_, err = s.askLaterStart(ctx, proto.Interaction{ID: id, MachineID: machine, SessionID: owner, Kind: proto.IxPermission,
		ToolName: "park_watch", ToolInput: input, SessionTitle: "Persona", DecisionClass: proto.DecisionDirection,
		Summary: i18n.T(s.lang(ctx), "assistant-schedule.watch_approval"), CreatedAt: now, ExpiresAt: now.Add(settingCardWait)})
	if err != nil {
		return fmt.Errorf("watch approval could not be published; not parked: %w", err)
	}
	s.logf("watch approval %s: pending in supervisor %s on computer %s", id, owner, machine)
	return fmt.Errorf("watch pending approval %s in supervisor conversation %s; not parked; retry after approval", id, owner)
}

// observeParkWatch evaluates only a successful execution. The first changed result establishes the baseline.
func observeParkWatch(w parkWatch, prev parkWatchObservation, result proto.RoutineCheckResult, runErr error, now time.Time) parkWatchObservation {
	next := prev
	next.CheckedAt = now
	next.Result = result
	next.Failure = nil
	next.Hit = false
	_, hashErr := hex.DecodeString(result.OutputHash)
	if runErr == nil && (hashErr != nil || len(result.OutputHash) != 64 || result.ExitCode < 0 || result.ExitCode > 1) {
		runErr = errInvalidWatchResult
	}
	if runErr != nil {
		code := assistantwire.TodoWaitWatchFailureCodeExecutionFailed
		switch {
		case errors.Is(runErr, context.DeadlineExceeded):
			code = assistantwire.TodoWaitWatchFailureCodeTimeout
		case errors.Is(runErr, context.Canceled):
			code = assistantwire.TodoWaitWatchFailureCodeCancelled
		case errors.Is(runErr, errInvalidWatchResult):
			code = assistantwire.TodoWaitWatchFailureCodeInvalidResult
		case errors.Is(runErr, errWatchUnavailable):
			code = assistantwire.TodoWaitWatchFailureCodeUnavailable
		}
		next.Failure = &assistantwire.TodoWaitWatchFailure{Code: code, Message: clip(runErr.Error(), 2048)}
		next.Failures++
		return next
	}
	next.Failures = 0
	switch w.Trigger {
	case "exit_code":
		next.Hit = result.ExitCode == w.ExitCode
	case "changed":
		if result.ExitCode == 0 {
			next.Hit = prev.Baseline != "" && prev.Baseline != result.OutputHash
			next.Baseline = result.OutputHash
		}
	case "match":
		next.Hit = result.ExitCode == 0 && result.Matched
	}
	return next
}

// sweepParkWatches reconstructs jobs from the review ledger and claims due jobs from durable storage.
func (s *Service) sweepParkWatches(ctx context.Context, now time.Time) {
	st, ok := s.store().(parkWatchStore)
	if !ok {
		return
	}
	tasks := s.todosWhere(ctx, "*", func(t *Todo) bool { return t.DoneAt == nil && t.Supervision.parking() != nil })
	for _, t := range tasks {
		p := t.Supervision.parking()
		if p.WatchStopped || p.Evidence == nil || p.Evidence.Kind != "watch" || p.Evidence.Watch == nil {
			continue
		}
		w := p.Evidence.Watch
		condition, _ := json.Marshal(w)
		if err := st.PutParkWatch(ctx, db.ParkWatchRow{TodoID: t.ID, ParkAt: p.At, Machine: w.Machine, Command: w.Command, Condition: condition, Until: p.Until, NextAt: now}); err != nil {
			s.logf("task %s: persist watch: %v", t.ID, err)
		}
	}
	rows, err := st.ClaimParkWatches(ctx, now)
	if err != nil {
		s.logf("claim parked watches: %v", err)
		return
	}
	// Each node enforces its own hard cap. The pass is bounded by the caller's context.
	var jobs sync.WaitGroup
	for _, row := range rows {
		jobs.Go(func() { s.checkParkWatch(ctx, st, row, now) })
	}
	jobs.Wait()
}

func (s *Service) checkParkWatch(ctx context.Context, st parkWatchStore, row db.ParkWatchRow, now time.Time) {
	t, ok := s.todoNow(row.TodoID)
	p := t.Supervision.parking()
	if !ok || t.DoneAt != nil || p == nil || p.WatchStopped || !sameWatchRound(p.At, row.ParkAt) || !now.Before(p.Until) {
		row.Stopped = true
		_, _ = st.FinishParkWatch(ctx, row)
		return
	}
	var w parkWatch
	var prev parkWatchObservation
	if json.Unmarshal(row.Condition, &w) != nil || json.Unmarshal(row.Observation, &prev) != nil || readParkWatch(&w) != nil {
		row.Stopped = true
		_, _ = st.FinishParkWatch(ctx, row)
		return
	}
	s.parkWatchApprovedRisk(&w)
	if row.WakeKey != "" {
		s.wakeParkWatch(ctx, row, prev)
		return
	}
	if w.Risk != "low" {
		approved, err := st.ParkWatchApproved(ctx, w.Machine, w.Command)
		if err != nil || !approved {
			return
		}
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(w.Timeout+3)*time.Second)
	defer cancel()
	call := s.call
	if s.devs != nil {
		call = s.nodeCall
	}
	var result proto.RoutineCheckResult
	nodes, announced := s.physicalDevices().(nodeAnnouncer)
	var err error
	if !announced || !nodes.NodeAnnounced(w.Machine, nodeproto.ParkWatch) {
		err = errWatchUnavailable
	} else {
		err = call(cctx, w.Machine, proto.MethodWatchCheck, proto.RoutineCheckParams{Command: w.Command, Timeout: w.Timeout, Match: w.Match}, &result)
	}
	next := observeParkWatch(w, prev, result, err, time.Now().UTC())
	s.logf("task %s: watch observation park=%s checked=%s baseline=%t hit=%t failures=%d error=%q", row.TodoID,
		row.ParkAt.Format(time.RFC3339Nano), next.CheckedAt.Format(time.RFC3339Nano), next.Baseline != "", next.Hit, next.Failures, next.failureMessage())
	row.NextAt = now.Add(time.Duration(w.Interval) * time.Second)
	wake := ""
	if next.Hit {
		wake = "hit@" + result.OutputHash
	}
	if next.Failures >= 3 && !prev.FailureTold {
		wake = "failures"
		next.FailureTold = true
	}
	row.NextAt = time.Now().UTC().Add(time.Duration(w.Interval) * time.Second)
	row.Observation, _ = json.Marshal(next)
	if wake != "" && row.WakeKey == "" {
		row.WakeKey = wake
	}
	changed, err := st.FinishParkWatch(ctx, row)
	if err != nil || !changed {
		return
	}
	s.todos.writing.Lock()
	_, _, publishErr := s.updateSupervision(ctx, row.TodoID, func(v *Supervision) bool {
		p := v.parking()
		current, exists := s.todoNow(row.TodoID)
		if !exists || current.DoneAt != nil || p == nil || p.WatchStopped || !sameWatchRound(p.At, row.ParkAt) {
			return false
		}
		p.WatchObservation = &next
		return true
	})
	s.todos.writing.Unlock()
	if publishErr != nil {
		s.logf("task %s: publish watch observation: %v", row.TodoID, publishErr)
	}
	if row.WakeKey != "" {
		s.wakeParkWatch(ctx, row, next)
	}
}

func (s *Service) wakeParkWatch(ctx context.Context, row db.ParkWatchRow, o parkWatchObservation) {
	s.todos.writing.Lock()
	defer s.todos.writing.Unlock()
	v, changed, err := s.updateSupervision(ctx, row.TodoID, func(v *Supervision) bool {
		p := v.parking()
		current, exists := s.todoNow(row.TodoID)
		if !exists || current.DoneAt != nil || p == nil || p.WatchStopped || !sameWatchRound(p.At, row.ParkAt) {
			return false
		}
		p.WatchObservation = &o
		v.State = reviewPending
		return true
	})
	if err != nil {
		s.logf("task %s: watch wake: %v", row.TodoID, err)
	}
	if changed {
		s.logf("task %s: watch requested review park=%s hit=%t failures=%d", row.TodoID, row.ParkAt.Format(time.RFC3339Nano), o.Hit, o.Failures)
		s.signal(superviseSignal{Todo: row.TodoID, Kind: sigReview, Key: reviewKey(&v)})
	}
}

// startParkWatchSweep never holds up supervision while a node is offline.
func (s *Service) startParkWatchSweep(ctx context.Context, now time.Time) {
	if !s.parkWatchSweep.TryLock() {
		return
	}
	go func() {
		defer s.parkWatchSweep.Unlock()
		bounded, cancel := context.WithTimeout(ctx, 150*time.Second)
		defer cancel()
		s.sweepParkWatches(bounded, now)
	}()
}

// agentParkWatchRequest admits a monitor only for the reporting agent's own task.
type agentParkWatchRequest struct {
	Condition parkWatch `json:"condition"`
	Until     string    `json:"until"`
	Wake      string    `json:"wake"`
	Target    string    `json:"target"`
}

func (s *Service) parkAgentWatch(ctx context.Context, t Todo, machine, session string, input agentParkWatchRequest, reason string, now time.Time) (string, error) {
	if t.DoneAt != nil || t.Supervision == nil {
		return "", errors.New("watch requires your open supervised task")
	}
	evidence := &ParkEvidence{Kind: "watch", Target: input.Target, Wake: input.Wake, NextActor: nextActorExternal, Watch: &input.Condition}
	p, err := readPark(reason, input.Until, parkExternalEvent, evidence, now)
	if err != nil {
		return "", err
	}
	if err := s.approveParkWatch(ctx, s.taskReceiver(ctx, t), p.Evidence.Watch); err != nil {
		return "", err
	}
	s.todos.writing.Lock()
	defer s.todos.writing.Unlock()
	_, changed, err := s.updateSupervision(ctx, t.ID, func(v *Supervision) bool {
		current, ok := s.taskOf(ctx, machine, session)
		if !ok || current.ID != t.ID || current.DoneAt != nil {
			return false
		}
		count := 1
		if previous := v.parking(); previous != nil {
			count = max(1, previous.Parks) + 1
			if count > 1+maxReparks {
				return false
			}
		}
		p.Evidence.RecordedBy = "agent:" + session
		v.Reviews = append(v.Reviews, TaskReview{At: now.UTC(), Verdict: reviewParked, Reason: p.Reason, Until: p.Until, WaitingOn: parkExternalEvent, Evidence: p.Evidence, Parks: count})
		v.State = reviewParked
		return true
	})
	if err != nil {
		return "", err
	}
	if !changed {
		return "", errors.New("task changed or consecutive parking limit reached")
	}
	return parkedAnswer(t.ID, p, s.location(ctx)), nil
}

// PostgreSQL timestamps keep microseconds; reviews are JSON and can retain nanoseconds.
func sameWatchRound(a, b time.Time) bool {
	return !a.IsZero() && a.Truncate(time.Microsecond).Equal(b.Truncate(time.Microsecond))
}

// Approval authorizes only the exact command/computer. It never parks a task on its own.
type parkWatchPermission struct {
	WhyOwner string `json:"why_owner"`
	Machine  string `json:"machine"`
	Command  string `json:"command"`
}

func (s *Service) recordParkWatchPermission(ctx context.Context, ix proto.Interaction, r proto.Resolution) error {
	if ix.ToolName != "park_watch" || ix.Kind != proto.IxPermission || !r.UserAllowed() {
		return nil
	}
	var input parkWatchPermission
	if json.Unmarshal(ix.ToolInput, &input) != nil || input.Machine == "" || input.Command == "" {
		return errors.New("invalid watch approval binding")
	}
	st, ok := s.store().(parkWatchStore)
	if !ok {
		return errors.New("watch approval requires durable storage")
	}
	return st.ApproveParkWatch(ctx, input.Machine, input.Command, ix.ID, time.Now().UTC())
}
