package assistant

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// roundTaskPlan is a round's task_plan of one dependency update in cwd, as the round's own conversation calls it.
func roundTaskPlan(g *grantFixture, machine, session, cwd string) (string, error) {
	raw, _ := json.Marshal(map[string]any{"tasks": []any{map[string]any{"title": "Update dependencies", "prompt": "Update and open a PR",
		"role": "worker", "machine": "box", "cwd": cwd, "permission": "bypassPermissions", "why": "the repository is on box"}}})
	return g.s.toolTaskPlanFrom(context.Background(), machine, session, raw)
}

// newestRun is the newest run of task id in session.
func newestRun(t *testing.T, s *Service, id, session string) ScheduleRun {
	t.Helper()
	sc, err := s.lockedSchedule(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer sc.mu.Unlock()
	for i := len(sc.runs) - 1; i >= 0; i-- {
		if sc.runs[i].RefID == id && sc.runs[i].SessionID == session {
			return sc.runs[i]
		}
	}
	t.Fatalf("no run of %s in %s", id, session)
	return ScheduleRun{}
}

// A scheduled round whose task_plan is refused because the schedule's previous round is still on the same task is in
// the schedule's history as skipped, with why; the previous round's run stays as it was (#20861).
func TestRoundRefusedForItsPreviousRoundsTaskIsRecordedSkipped(t *testing.T) {
	g := newGrantFixture(t)
	machine, session := g.round("deps", nil)
	out, err := roundTaskPlan(g, machine, session, "/wt/app/deps-1")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	g.s.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/task-plans/"+planIDPattern.FindString(out)+"/start", strings.NewReader(`{"schedule_grant":true}`)))
	waitFor(t, "the first round's agent", func() bool { return fakeStarts(g.f) == 1 && len(onlyTodo(g.s).Agents) == 1 })
	g.s.endRound(machine, session, "deps")

	machine, session2 := g.round("deps", nil)
	if _, err := roundTaskPlan(g, machine, session2, "/wt/app/deps-2"); err == nil || !strings.Contains(err.Error(), "matches this request") {
		t.Fatalf("the next round's same task while the first runs: %v", err)
	}
	run := newestRun(t, g.s, "deps", session2)
	if run.Status != runSkipped || !strings.Contains(run.Error, "Update dependencies") {
		t.Fatalf("the refused round's run = %+v, want skipped with the previous round's task named", run)
	}
	if first := newestRun(t, g.s, "deps", session); first.Status != runOK {
		t.Fatalf("the previous round's run = %+v, want it left ok", first)
	}
	if task, _ := taskByID(g.s, "deps"); task.LastStatus != runSkipped {
		t.Fatalf("the schedule's last status = %q, want skipped", task.LastStatus)
	}
}

// A round refused because of a to-do it made itself (it planned the same task twice) keeps its run as it was: only the
// schedule's earlier round makes the round a skip.
func TestRoundRefusedForItsOwnTaskKeepsItsRun(t *testing.T) {
	g := newGrantFixture(t)
	machine, session := g.round("deps", nil)
	out, err := roundTaskPlan(g, machine, session, "/wt/app/deps-1")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	g.s.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/task-plans/"+planIDPattern.FindString(out)+"/start", strings.NewReader(`{"schedule_grant":true}`)))
	waitFor(t, "the round's agent", func() bool { return fakeStarts(g.f) == 1 && len(onlyTodo(g.s).Agents) == 1 })
	if _, err := roundTaskPlan(g, machine, session, "/wt/app/deps-1"); err == nil || !strings.Contains(err.Error(), "matches this request") {
		t.Fatalf("the round's same task planned again: %v", err)
	}
	if run := newestRun(t, g.s, "deps", session); run.Status != runOK || run.Error != "" {
		t.Fatalf("the round's run = %+v, want it left as it was", run)
	}
}
