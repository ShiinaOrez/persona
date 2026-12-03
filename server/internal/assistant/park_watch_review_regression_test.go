package assistant

import (
	"context"
	"encoding/json"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"strings"
	"testing"
	"time"
)

func TestParkWatchReviewPersistsBeforeSuccess(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	st := &parkWatchTestStore{memStore: &memStore{}}
	s.setStore(func() Store { return st })
	setSettings(t, s, func(v *Settings) { v.Main = "conv1"; v.MainMachineID = "box" })
	a := parkEvidenceArgs("external_event")
	a["todo_id"] = task.ID
	e := a["evidence"].(map[string]any)
	e["kind"] = "watch"
	delete(e, "url")
	e["watch"] = map[string]any{"machine": "box", "command": "gh run list", "trigger": "changed", "interval_s": 60, "timeout_s": 10}
	raw, _ := json.Marshal(a)
	reply, err := s.toolTaskReview(t.Context(), "conv1", raw)
	if err != nil {
		t.Fatal(err)
	}
	got := todoNow(s, task.ID)
	if p := got.Supervision.parking(); p == nil || p.Evidence == nil || p.Evidence.Watch == nil {
		t.Fatalf("success without watch: %s; supervision=%+v", reply, got.Supervision)
	}
}

func TestParkWatchSurvivesAgentReply(t *testing.T) {
	for _, event := range []string{"working", "native loop reply", "judged done", "stale judged done"} {
		t.Run(event, func(t *testing.T) {
			s, _, task := newSupervisedService(t)
			holdDigest(s)
			before := task
			now := time.Now().UTC()
			_, _, err := s.updateSupervision(t.Context(), task.ID, func(v *Supervision) bool {
				v.State = reviewParked
				v.Reviews = append(v.Reviews, TaskReview{At: now, Verdict: reviewParked, Until: now.Add(time.Hour), Evidence: &ParkEvidence{Kind: "watch", Watch: &parkWatch{Machine: "box", Command: "gh run list", Trigger: "changed"}}})
				return true
			})
			if err != nil {
				t.Fatal(err)
			}
			task = todoNow(s, task.ID)
			switch event {
			case "working":
				s.supervisedWorking(t.Context(), task)
			case "native loop reply":
				s.finishNativeLoopPark(t.Context(), task, now.Add(time.Second))
			case "judged done":
				s.superviseJudged(t.Context(), task, now.Add(time.Second), taskDoneCheck{Verdict: verdictDone, Reason: "Reported status"}, nil)
			case "stale judged done":
				s.superviseJudged(t.Context(), before, now.Add(-time.Second), taskDoneCheck{Verdict: verdictDone, Reason: "Reported status"}, nil)
			}
			got := todoNow(s, task.ID)
			if p := got.Supervision.parking(); p == nil || !p.At.Equal(now) {
				t.Fatalf("%s ended watch: %+v", event, got.Supervision)
			}
			if got.DoneAt != nil {
				t.Fatal("reply completed task")
			}
		})
	}
}

type parkWatchReplyDevices struct {
	*fleetDevs
	hash  string
	calls int
}

func (d *parkWatchReplyDevices) NodeAnnounced(_, capability string) bool {
	return capability == nodeproto.ParkWatch
}
func (d *parkWatchReplyDevices) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	if method != proto.MethodWatchCheck {
		return d.fleetDevs.CallNode(ctx, id, method, params)
	}
	d.calls++
	return json.Marshal(proto.RoutineCheckResult{OutputHash: d.hash})
}

func TestParkWatchChangedStillWakesAfterAgentReply(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	st := &parkWatchTestStore{memStore: &memStore{}}
	s.setStore(func() Store { return st })
	d := &parkWatchReplyDevices{fleetDevs: newFleetDevs(), hash: strings.Repeat("a", 64)}
	s.devs = d
	now := time.Now().UTC()
	spec := &parkWatch{Machine: "box", Command: "gh run list", Trigger: "changed", Interval: 60, Timeout: 10}
	_, _, err := s.updateSupervision(t.Context(), task.ID, func(v *Supervision) bool {
		v.State = reviewParked
		v.Reviews = append(v.Reviews, TaskReview{At: now, Verdict: reviewParked, Until: now.Add(time.Hour), Evidence: &ParkEvidence{Kind: "watch", Watch: spec}})
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	condition, _ := json.Marshal(spec)
	row := db.ParkWatchRow{TodoID: task.ID, ParkAt: now, Condition: condition, Observation: json.RawMessage(`{}`), Until: now.Add(time.Hour)}
	s.checkParkWatch(t.Context(), st, row, now)
	if d.calls != 1 || todoNow(s, task.ID).Supervision.parking() == nil {
		t.Fatal("first observation failed to preserve parked baseline")
	}
	s.supervisedWorking(t.Context(), todoNow(s, task.ID))
	s.superviseJudged(t.Context(), todoNow(s, task.ID), now, taskDoneCheck{Verdict: verdictDone, Reason: "Status reply"}, nil)
	row = st.row
	d.hash = strings.Repeat("b", 64)
	s.checkParkWatch(t.Context(), st, row, now.Add(time.Minute))
	got := todoNow(s, task.ID)
	if d.calls != 2 || got.Supervision.State != reviewPending || got.DoneAt != nil || st.row.WakeKey == "" {
		t.Fatalf("changed result lost after reply: calls=%d state=%s row=%+v", d.calls, got.Supervision.State, st.row)
	}
}

func TestParkWatchUnapprovedAdmissionDoesNotClaimSuccess(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	st := &parkWatchTestStore{memStore: &memStore{}}
	s.setStore(func() Store { return st })
	setSettings(t, s, func(v *Settings) { v.Main = "conv1"; v.MainMachineID = "box" })
	a := parkEvidenceArgs("external_event")
	a["todo_id"] = task.ID
	e := a["evidence"].(map[string]any)
	e["kind"] = "watch"
	delete(e, "url")
	e["watch"] = map[string]any{"machine": "box", "command": "custom-cli get jobs", "trigger": "changed", "interval_s": 60, "timeout_s": 10}
	raw, _ := json.Marshal(a)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	reply, err := s.toolTaskReview(ctx, "conv1", raw)
	if err == nil || !strings.Contains(err.Error(), "pending approval") || !strings.Contains(err.Error(), "not parked") || strings.Contains(reply, "is parked") {
		t.Fatalf("unapproved admission claimed success: %q %v", reply, err)
	}
	if todoNow(s, task.ID).Supervision.parking() != nil {
		t.Fatal("unapproved watch persisted")
	}
}

type parkWatchPermissionStore struct {
	*parkWatchTestStore
	granted map[string]bool
}

func (st *parkWatchPermissionStore) ApproveParkWatch(_ context.Context, machine, command, _ string, _ time.Time) error {
	if st.granted == nil {
		st.granted = map[string]bool{}
	}
	st.granted[machine+"\n"+command] = true
	return nil
}
func (st *parkWatchPermissionStore) ParkWatchApproved(_ context.Context, machine, command string) (bool, error) {
	return st.granted[machine+"\n"+command], nil
}

func TestParkWatchPendingApprovalRoutesToSupervisorAndRequiresRetry(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	st := &parkWatchPermissionStore{parkWatchTestStore: &parkWatchTestStore{memStore: &memStore{}}}
	s.setStore(func() Store { return st })
	setSettings(t, s, func(v *Settings) { v.Main = "conv1"; v.MainMachineID = "supervisor-box" })
	w := &parkWatch{Machine: "execution-box", Command: "custom-cli get jobs", Trigger: "changed"}
	for i := 0; i < 2; i++ {
		err := s.approveParkWatch(t.Context(), "conv1", w)
		if err == nil || !strings.Contains(err.Error(), "pending approval") || !strings.Contains(err.Error(), "not parked") {
			t.Fatalf("pending receipt: %v", err)
		}
	}
	if len(s.askLaters.list) != 1 {
		t.Fatalf("duplicate approval cards: %d", len(s.askLaters.list))
	}
	ix := s.askLaters.list[0].Interaction
	if ix.SessionID != "conv1" || ix.MachineID != "supervisor-box" || !ix.Resumable || questionOwnerSource(ix) == "" {
		t.Fatalf("approval hidden on execution computer: %+v", ix)
	}
	if err := s.recordParkWatchPermission(t.Context(), ix, proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	if len(st.granted) != 0 {
		t.Fatal("unanswered card granted approval")
	}
	allow := false
	if err := s.recordParkWatchPermission(t.Context(), ix, proto.Resolution{Allow: &allow}); err != nil {
		t.Fatal(err)
	}
	if len(st.granted) != 0 {
		t.Fatal("denied card granted approval")
	}
	allow = true
	if err := s.recordParkWatchPermission(t.Context(), ix, proto.Resolution{Allow: &allow, Late: true}); err != nil {
		t.Fatal(err)
	}
	if len(st.granted) != 0 {
		t.Fatal("expired card granted approval")
	}
	if err := s.recordParkWatchPermission(t.Context(), ix, proto.Resolution{Allow: &allow, AnsweredBy: proto.AnsweredByAssistant}); err != nil {
		t.Fatal(err)
	}
	if len(st.granted) != 0 {
		t.Fatal("assistant substituted for owner approval")
	}
	restored, _ := newQuietServiceOn(t, st)
	holdDigest(restored)
	restored.loadAskLater(t.Context())
	cards := restored.pendingQuestions()
	if len(cards) != 1 || cards[0].ID != ix.ID || cards[0].SessionID != "conv1" || cards[0].MachineID != "supervisor-box" {
		t.Fatalf("pending card lost on restore: %+v", cards)
	}
	s.questions.mu.Lock()
	q := s.questions.m[ix.ID]
	s.questions.mu.Unlock()
	if err := s.askLaterEnded(t.Context(), q, proto.Resolution{Allow: &allow}); err != nil {
		t.Fatal(err)
	}
	if len(st.granted) != 1 {
		t.Fatal("permission lifecycle did not persist owner approval")
	}
	if todoNow(s, task.ID).Supervision.parking() != nil {
		t.Fatal("approval silently parked a task")
	}
	if err := s.approveParkWatch(t.Context(), "conv1", w); err != nil {
		t.Fatalf("approved retry: %v", err)
	}
	changed := *w
	changed.Command += " --other"
	if yes, _ := st.ParkWatchApproved(t.Context(), changed.Machine, changed.Command); yes {
		t.Fatal("approval matched changed arguments")
	}
	changed = *w
	changed.Machine = "other-box"
	if yes, _ := st.ParkWatchApproved(t.Context(), changed.Machine, changed.Command); yes {
		t.Fatal("approval matched another computer")
	}
}
