package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

var errCriterionChanged = errors.New("criterion evidence changed; reload and review again")

// criterionView uses dated provider facts without rewriting the checked revision or its author.
func criterionView(t Todo, c db.TodoCriterion) db.TodoCriterion {
	c.Review = nil
	proofAt := c.EvidenceAt
	if proofAt == nil {
		proofAt = c.At
	}
	c.Artifacts = artifactViews(t, c.Artifacts, proofAt)
	if c.State == "met" && slices.ContainsFunc(c.Artifacts, func(a assistantwire.CriterionArtifact) bool { return a.Stale }) {
		c.State = "pending"
	}
	return c
}

// artifactViews shares dated provider observations across formal criteria and task goals.
func artifactViews(t Todo, artifacts []assistantwire.CriterionArtifact, proofAt *time.Time) []assistantwire.CriterionArtifact {
	artifacts = slices.Clone(artifacts)
	facts := slices.Clone(t.OtherPRs)
	if t.PRStatus != nil {
		facts = append(facts, *t.PRStatus)
	}
	for i := range artifacts {
		a := &artifacts[i]
		// Expiry requires a pinned revision and provider evidence, never an old claim flag.
		a.Stale = false

		for _, observation := range t.criterionObservations {
			if observation.Kind != a.Kind || triageNormalizePRURL(observation.URL) != triageNormalizePRURL(a.URL) || a.Kind == assistantwire.CriterionArtifactKindDeploy && observation.HeadOid != a.HeadOid {
				continue
			}
			observedAt, _ := time.Parse(time.RFC3339Nano, observation.ObservedAt)
			prior, _ := time.Parse(time.RFC3339Nano, a.ObservedAt)
			if observedAt.Before(prior) {
				continue
			}
			a.CurrentHeadOid, a.CurrentBuild, a.ObservedAt, a.ObservedState, a.VersionChangedAt = observation.CurrentHeadOid, observation.CurrentBuild, observation.ObservedAt, observation.ObservedState, observation.VersionChangedAt
			changedAt, _ := time.Parse(time.RFC3339Nano, observation.VersionChangedAt)
			a.Stale = a.Kind == assistantwire.CriterionArtifactKindPr && a.ObservedState != "merged" && a.HeadOid != "" && (a.CurrentHeadOid != "" && a.HeadOid != a.CurrentHeadOid || proofAt != nil && changedAt.After(*proofAt))
		}
		if a.Kind == assistantwire.CriterionArtifactKindDeploy {
			// A build identity is not proof that a checked change was removed.
			a.Stale = a.HeadOid != "" && a.ObservedState == "not_in"
		}
		if a.Kind != assistantwire.CriterionArtifactKindPr {
			continue
		}
		for _, f := range facts {
			if triageNormalizePRURL(f.URL) != triageNormalizePRURL(a.URL) {
				continue
			}
			prior, _ := time.Parse(time.RFC3339Nano, a.ObservedAt)
			if f.CheckedAt.Before(prior) {
				continue
			}
			if a.ObservedState == "merged" && f.State != "merged" {
				continue
			}
			a.CurrentHeadOid, a.ObservedAt = f.HeadOID, f.CheckedAt.UTC().Format(time.RFC3339Nano)
			a.ObservedState = "review"
			if f.State == "merged" || f.State == "closed" {
				a.ObservedState = assistantwire.CriterionObservedState(f.State)
			} else if f.Conflicts {
				a.ObservedState = "conflicts"
			}
			if f.State != "merged" && a.HeadOid != "" && f.HeadOID != "" && a.HeadOid != f.HeadOID {
				a.Stale = true
			}
		}
		// A forge-confirmed merge is terminal; later head observations cannot revoke it.
		if a.Kind == assistantwire.CriterionArtifactKindPr && a.ObservedState == "merged" {
			a.Stale = false
		}
	}
	return artifacts
}

func criterionRevision(t Todo, c db.TodoCriterion) string {
	c.Review = nil
	c.Artifacts = slices.Clone(c.Artifacts)
	for i := range c.Artifacts {
		c.Artifacts[i].ObservedAt = ""
	}
	data, _ := json.Marshal(struct {
		ID       string
		Reopened *time.Time
		Criteria []string
		Entry    db.TodoCriterion
	}{t.ID, t.ReopenedAt, t.Supervision.DoneWhen, c})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func projectCriterionReviews(t *Todo) {
	if t.Supervision == nil {
		return
	}
	for i, c := range t.Supervision.Criteria {
		c = criterionView(*t, c)
		if t.DoneAt == nil {
			actions := []assistantwire.CriterionAction{assistantwire.CriterionActionReturn}
			if (strings.TrimSpace(c.Evidence) != "" || len(c.Artifacts) > 0) && !slices.ContainsFunc(c.Artifacts, func(a assistantwire.CriterionArtifact) bool {
				return a.Kind == assistantwire.CriterionArtifactKindDeploy && a.Stale
			}) {
				actions = append([]assistantwire.CriterionAction{assistantwire.CriterionActionPass}, actions...)
			}
			c.Review = &assistantwire.CriterionReview{Revision: criterionRevision(*t, c), Actions: actions}
		}
		t.Supervision.Criteria[i] = c
	}
}

func (s *Service) criterionReviewRoutes() {
	s.criterionEvidenceRefreshRoutes()
	s.handle("POST /api/v1/todos/{id}/criteria/review", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot review criteria"))
			return
		}
		var in struct {
			Criterion string                        `json:"criterion"`
			Revision  string                        `json:"revision"`
			Action    assistantwire.CriterionAction `json:"action"`
			Reason    string                        `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&in); err != nil || strings.TrimSpace(in.Criterion) == "" || in.Revision == "" || !in.Action.Valid() || in.Action == "return" && strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 1000 {
			apierr.Write(w, http.StatusBadRequest, errors.New("criterion, revision, pass/return and a return reason are required"))
			return
		}
		id := r.PathValue("id")
		if err := s.ensureTodosLoaded(r.Context()); err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		s.reviewDismissals.actions.acquire(id)
		defer s.reviewDismissals.actions.release(id)
		task, ok := s.todoNow(id)
		if !ok {
			apierr.Write(w, http.StatusNotFound, db.ErrTodoNotFound)
			return
		}
		if task.DoneAt != nil || task.Supervision == nil {
			apierr.Write(w, http.StatusConflict, errCriterionChanged)
			return
		}
		// Refresh the local serving build before admitting a review; a failed read never fabricates a build.
		s.refreshServingCriterionBuilds(r.Context())
		task, _ = s.todoNow(id)
		now := time.Now().UTC()
		matched := false
		_, changed, err := s.updateSupervisionGuarded(r.Context(), id, func(cur Todo) bool { task = cur; return cur.DoneAt == nil }, func(v *Supervision) bool {
			matches := 0
			index := -1
			for i, c := range v.Criteria {
				if c.Criterion == in.Criterion {
					matches++
					index = i
				}
			}
			if matches != 1 {
				return false
			}
			current := task
			current.Supervision = v
			c := criterionView(current, v.Criteria[index])
			if criterionRevision(current, c) != in.Revision {
				return false
			}
			if in.Action == "pass" && strings.TrimSpace(c.Evidence) == "" && len(c.Artifacts) == 0 {
				return false
			}

			proofAt := c.EvidenceAt
			if proofAt == nil {
				proofAt = c.At
			}
			if c.EvidenceAt == nil && c.At != nil {
				at := *c.At
				c.EvidenceAt = &at
			}
			for i := range c.Artifacts {
				a := &c.Artifacts[i]
				if in.Action == "pass" {
					if a.Kind == assistantwire.CriterionArtifactKindDeploy && a.Stale || a.Stale && a.CurrentHeadOid == "" && a.CurrentBuild == "" {
						return false
					}

					observedAt, _ := time.Parse(time.RFC3339Nano, a.ObservedAt)
					eligible := proofAt == nil || !observedAt.Before(*proofAt)
					if a.Stale && !eligible {
						return false
					}
					if eligible && a.Kind == assistantwire.CriterionArtifactKindPr && a.CurrentHeadOid != "" {
						a.HeadOid = a.CurrentHeadOid
					}
					if eligible && a.CurrentBuild != "" {
						a.Build = a.CurrentBuild
					}
					a.Stale = false
				}
			}
			c.State, c.By, c.At = "met", "user", &now
			c.ReturnPending = false
			c.ReturnReason = ""
			c.EvidenceAt = &now
			if in.Action == "return" {
				c.State = "not_met"
				c.ReturnReason = strings.TrimSpace(in.Reason)
				c.ReturnPending = true
				c.EvidenceAt = proofAt
			}

			for i := range c.Artifacts {
				a := &c.Artifacts[i]
				a.CurrentHeadOid, a.CurrentBuild, a.ObservedAt, a.ObservedState, a.VersionChangedAt = "", "", "", "", ""
				a.Stale = false
			}
			c.Review = nil
			v.Criteria[index] = c
			matched = true
			// A criterion decision never consumes a task-level decision or closes the task.
			return true
		})
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		if !changed || !matched {
			apierr.Write(w, http.StatusConflict, errCriterionChanged)
			return
		}
		delivery := "none"
		if in.Action == "return" {
			text := prompts.RenderCriterionRework(in.Criterion, strings.TrimSpace(in.Reason), string(s.lang(r.Context())))
			if _, err := s.sendToTask(r.Context(), task, text); err != nil {
				delivery = "failed"
				s.logf("task %s: criterion return recorded, Agent delivery failed: %v", id, err)
			} else {
				delivery = "sent"
			}
		}
		current, _ := s.todoNow(id)
		apierr.WriteJSON(w, map[string]any{"todo": s.withBrief(formatTodo(current)), "delivery": delivery})
	})
}

// observeCriterionPR adds reference facts without changing delivery roles or the supervision activity clock.
func (s *Service) observeCriterionPR(ctx context.Context, id string, status TodoPRStatus) {
	task, ok := s.todoNow(id)
	if !ok || !slices.ContainsFunc(criterionPRs(task), func(u string) bool { return triageNormalizePRURL(u) == triageNormalizePRURL(status.URL) }) {
		return
	}
	state := assistantwire.CriterionObservedStateReview
	if status.State == "merged" || status.State == "closed" {
		state = assistantwire.CriterionObservedState(status.State)
	} else if status.Conflicts {
		state = "conflicts"
	}
	observation := assistantwire.CriterionArtifact{Kind: assistantwire.CriterionArtifactKindPr, URL: status.URL, CurrentHeadOid: status.HeadOID, ObservedAt: status.CheckedAt.UTC().Format(time.RFC3339Nano), ObservedState: state}
	if err := s.recordCriterionObservation(ctx, id, observation); err != nil {
		s.logf("task %s: criterion observation: %v", id, err)
	}
}

func criterionPRs(t Todo) []string {
	var urls []string
	observed := map[string]string{}
	if t.Supervision == nil {
		return urls
	}
	for _, c := range t.Supervision.Criteria {
		for _, a := range criterionView(t, c).Artifacts {
			if a.Kind == assistantwire.CriterionArtifactKindPr && !slices.Contains(urls, a.URL) {
				urls = append(urls, a.URL)
				observed[a.URL] = a.ObservedAt
			}
		}
	}
	// Goal-only tasks register products on their review rather than a formal criterion ledger.
	if n := len(t.Supervision.Reviews); n > 0 {
		for _, check := range t.Supervision.Reviews[n-1].Checks {
			for _, a := range artifactViews(t, check.Artifacts, &t.Supervision.Reviews[n-1].At) {
				if a.Kind == assistantwire.CriterionArtifactKindPr && !slices.Contains(urls, a.URL) {
					urls = append(urls, a.URL)
					observed[a.URL] = a.ObservedAt
				}
			}
		}
	}
	slices.SortStableFunc(urls, func(a, b string) int { return strings.Compare(observed[a], observed[b]) })
	return urls
}

func (s *Service) refreshServingCriterionBuilds(ctx context.Context) {
	reader, ok := s.hub.(interface {
		ServingBuild(context.Context) (string, error)
	})
	if !ok {
		return
	}
	build, err := reader.ServingBuild(ctx)
	if err != nil || build == "" {
		return
	}
	hub, err := s.runningHubCommit(ctx)
	if err != nil {
		return
	}
	s.observeCriterionDeployment(ctx, build, hub, time.Now().UTC())
}

// Legacy callers can report identity without claiming commit containment.
func (s *Service) observeCriterionBuild(ctx context.Context, build string, at time.Time) {
	s.observeCriterionDeployment(ctx, build, "", at)
}
