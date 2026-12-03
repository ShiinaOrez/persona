package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (s *Service) parkWatchRoutes() {
	for _, action := range []string{"check", "stop"} {
		s.handle("POST /api/v1/todos/{id}/watch/"+action, func(w http.ResponseWriter, r *http.Request) {
			if !fullRole(r) {
				apierr.Write(w, http.StatusForbidden, errors.New(i18n.T(s.lang(r.Context()), "assistant-schedule.watch_control_owner")))
				return
			}
			var input struct {
				ParkAt time.Time `json:"park_at"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil || input.ParkAt.IsZero() {
				apierr.Write(w, http.StatusBadRequest, errors.New(i18n.T(s.lang(r.Context()), "assistant-schedule.watch_control_round")))
				return
			}
			if err := s.ensureTodosLoaded(r.Context()); err != nil {
				apierr.Write(w, http.StatusServiceUnavailable, err)
				return
			}
			s.todos.writing.Lock()
			defer s.todos.writing.Unlock()
			t, ok := s.todoNow(r.PathValue("id"))
			p := t.Supervision.parking()
			if !ok || t.DoneAt != nil || p == nil || !p.At.Equal(input.ParkAt) || p.WatchStopped || p.Evidence == nil || p.Evidence.Watch == nil {
				apierr.Write(w, http.StatusConflict, errors.New(i18n.T(s.lang(r.Context()), "assistant-schedule.watch_control_inactive")))
				return
			}
			st, ok := s.store().(parkWatchStore)
			if !ok {
				apierr.Write(w, http.StatusServiceUnavailable, errors.New(i18n.T(s.lang(r.Context()), "assistant-schedule.watch_control_unavailable")))
				return
			}
			condition, _ := json.Marshal(p.Evidence.Watch)
			now := time.Now().UTC()
			if err := st.PutParkWatch(r.Context(), db.ParkWatchRow{TodoID: t.ID, ParkAt: p.At, Machine: p.Evidence.Watch.Machine, Command: p.Evidence.Watch.Command, Condition: condition, Until: p.Until, NextAt: now}); err != nil {
				apierr.Write(w, http.StatusInternalServerError, err)
				return
			}
			stopped := action == "stop"
			if stopped {
				_, _, err := s.updateSupervision(r.Context(), t.ID, func(v *Supervision) bool {
					held := v.parking()
					if held == nil || !held.At.Equal(input.ParkAt) {
						return false
					}
					held.WatchStopped = true
					return true
				})
				if err != nil {
					apierr.Write(w, http.StatusInternalServerError, err)
					return
				}
				// The ledger revokes the watch first. A failed job-row update is repaired
				// when the scheduler sees WatchStopped; it must never revive the watch.
				if _, err := st.ControlParkWatch(r.Context(), t.ID, input.ParkAt, true, now); err != nil {
					s.logf("task %s: stop watch job: %v", t.ID, err)
				}
				w.WriteHeader(http.StatusNoContent)
			} else {
				changed, err := st.ControlParkWatch(r.Context(), t.ID, input.ParkAt, stopped, now)
				if err != nil {
					apierr.Write(w, http.StatusInternalServerError, err)
					return
				}
				if !changed {
					apierr.Write(w, http.StatusConflict, errors.New(i18n.T(s.lang(r.Context()), "assistant-schedule.watch_control_inactive")))
					return
				}
				s.startParkWatchSweep(context.WithoutCancel(r.Context()), now)
				w.WriteHeader(http.StatusAccepted)
			}
		})
	}
}
