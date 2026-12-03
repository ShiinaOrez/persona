package assistant

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// AGY subscriptions have model-specific tiers. A failure is not evidence that every model is exhausted.
func (r LauncherHealth) agyQuota() bool {
	return r.Kind == errKindUsageLimit && (r.Agent == "agy" || r.Launcher == "agy")
}

func sessionLimitModels(sess proto.Session, text string) []string {
	if (sess.Agent == "agy" || sess.Launcher == "agy") && sess.Model != "" {
		return []string{"model:" + strings.ToLower(sess.Model)}
	}
	return limitFamilies(text)
}

// agyModelQuota returns only the exact model's live evidence. Unknown models never exclude the whole launcher.
func (r LauncherHealth) agyModelQuota(model string) (*time.Time, bool) {
	if !r.agyQuota() || r.State == healthOK || model == "" {
		return nil, false
	}
	key := "model:" + strings.ToLower(model)
	for _, name := range r.limitModels() {
		if name != key {
			continue
		}
		if reset, ok := r.limitResets()[name]; ok {
			return &reset, true
		}
		return nil, true
	}
	return nil, false
}

func (s *Service) modelQuotaUnavailable(ctx context.Context, machine, launcher, model string) (LauncherHealth, bool) {
	h, _ := s.launcherHealth(ctx, machine, launcher)
	_, blocked := h.agyModelQuota(model)
	return h, blocked
}

// agyDefaultModelExhausted: launcher, an Antigravity launcher on machine, has a live quota record naming the model it
// runs when no model is given, so a start with no model (a retry's launcher-only alternative) would hit that limit
// again. AGY quota is per model and keeps the launcher selectable (#19402); an automatic retry still falls back from an
// exhausted agy to Claude (#18963). The default comes from the cached model list, else the node's when there is such a
// record; an unknown default, or a record naming no model, keeps the launcher.
func (s *Service) agyDefaultModelExhausted(ctx context.Context, machine, launcher, agent string) bool {
	if launcher != "agy" && agent != "agy" {
		return false
	}
	h, ok := s.launcherHealth(ctx, machine, launcher)
	if !ok || !h.agyQuota() || h.State == healthOK || len(h.limitModels()) == 0 {
		return false
	}
	rows := s.cachedLauncherModelRows(ctx, machine, launcher)
	if len(rows) == 0 {
		if res, err := s.askLauncherModels(ctx, machine, launcher, false); err == nil {
			rows = res.Models
		}
	}
	for _, m := range rows {
		if !m.Default {
			continue
		}
		for _, id := range []string{m.ID, m.Resolved} {
			if _, blocked := h.agyModelQuota(id); blocked {
				return true
			}
		}
	}
	return false
}

func (s *Service) launcherModelQuotaView(ctx context.Context, machine, launcher string, models proto.LauncherModels) map[string]*time.Time {
	h, _ := s.launcherHealth(ctx, machine, launcher)
	var limits map[string]*time.Time
	for _, model := range models.Models {
		ids := append([]string{model.ID, model.Resolved}, model.Aliases...)
		for _, id := range ids {
			if reset, blocked := h.agyModelQuota(id); blocked {
				if limits == nil {
					limits = map[string]*time.Time{}
				}
				limits[model.ID] = reset
				break
			}
		}
	}
	return limits
}

const agyQuotaCooldownInitial = 5 * time.Minute
const agyQuotaCooldownMax = 30 * time.Minute

type modelQuotaCooldown struct {
	Failures  int       `json:"failures"`
	CheckedAt time.Time `json:"checked_at"`
}

func (c modelQuotaCooldown) delay() time.Duration {
	delay := agyQuotaCooldownInitial
	for n := 1; n < c.Failures && delay < agyQuotaCooldownMax; n++ {
		delay *= 2
	}
	return min(delay, agyQuotaCooldownMax)
}

// A reset is only an estimate. Only a real successful call clears a model's quota failure.
func (r LauncherHealth) agyQuotaProbe(now time.Time) (model string, due bool) {
	var earliest time.Time
	for _, key := range r.limitModels() {
		if !strings.HasPrefix(key, "model:") {
			continue
		}
		cooldown, ok := r.ModelCooldowns[key]
		if !ok {
			cooldown = modelQuotaCooldown{Failures: 1, CheckedAt: r.CheckedAt}
		}
		next := cooldown.CheckedAt.Add(cooldown.delay())
		if model == "" || next.Before(earliest) {
			model = strings.TrimPrefix(key, "model:")
			earliest = next
		}
	}
	if model == "" {
		earliest = r.CheckedAt.Add((modelQuotaCooldown{Failures: r.Fails}).delay())
	}
	return model, !now.Before(earliest)
}

func (r *LauncherHealth) recordModelCooldown(result healthResult, at time.Time) {
	if !r.agyQuota() || r.State == healthOK {
		r.ModelCooldowns = nil
		return
	}
	r.ModelCooldowns = maps.Clone(r.ModelCooldowns)
	if r.ModelCooldowns == nil {
		r.ModelCooldowns = map[string]modelQuotaCooldown{}
	}
	key := "model:" + strings.ToLower(result.model)
	if result.ok {
		delete(r.ModelCooldowns, key)
	} else if result.model != "" {
		cooldown := r.ModelCooldowns[key]
		if result.manual {
			cooldown.Failures = 0
		}
		cooldown.Failures++
		cooldown.CheckedAt = at
		r.ModelCooldowns[key] = cooldown
	}
	maps.DeleteFunc(r.ModelCooldowns, func(key string, _ modelQuotaCooldown) bool { return !slices.Contains(r.LimitModels, key) })
	if len(r.ModelCooldowns) == 0 {
		r.ModelCooldowns = nil
	}
}

// Wake at a model's cooldown boundary instead of waiting for the next general five-minute tick.
func (s *Service) healthRoundDelay(now time.Time) time.Duration {
	delay := healthTick
	book := &s.health
	book.mu.Lock()
	defer book.mu.Unlock()
	consider := func(c modelQuotaCooldown) {
		if wait := c.CheckedAt.Add(c.delay()).Sub(now); wait > 0 && wait < delay {
			delay = wait
		}
	}
	for _, h := range book.recs {
		if !h.agyQuota() || h.State == healthOK {
			continue
		}
		if len(h.ModelCooldowns) == 0 {
			failures := h.Fails
			if len(h.limitModels()) > 0 {
				failures = 1
			}
			consider(modelQuotaCooldown{Failures: failures, CheckedAt: h.CheckedAt})
		} else {
			for _, c := range h.ModelCooldowns {
				consider(c)
			}
		}
	}
	return delay
}
