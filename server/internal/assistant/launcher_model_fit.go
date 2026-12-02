package assistant

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// ---- a caller's model on the launcher a new Agent starts with ----
//
// A model the caller named itself (task_plan, agent_start) was only checked for its spelling (checkModelID), so a model
// family such as "gemini" reached the launcher as a model ID and the start failed there ("Unknown model ID: gemini").
// fitStartModel holds that model to the launcher's own list before anything starts, and a model of a family the
// launcher lists none of is refused with the models it does list. A list that can't be read or names models of no
// family the hub can tell (aliases, a gateway's own names), or a model of a family the list has (perhaps newer than the
// list), goes on as before: nothing is refused or replaced on a guess.
//
// A bare family name is never a model ID on its own, wherever it came from (the caller, a tier or one of its
// candidates, Model configuration), so it never reaches a node as one (familyModelOn): it becomes the launcher's model
// of that family (its listed default, else the first it lists; for a Persona-managed launcher or a channel's alias
// without a readable list, its own default or models), or, where nothing names one, the launcher's own default when
// its agent runs that family (agy Gemini, Codex GPT, Claude Code Claude). Otherwise the start is refused before
// anything runs. Only a launcher that lists the family name itself keeps it.

// modelFamilies are the family names a caller may give in place of a model ID (proto.ModelFamily).
var modelFamilies = []string{"claude", "gemini", "gpt"}

// fitModelListMax bounds the models a refusal names.
const fitModelListMax = 8

// bareModelFamily is the family model names when it is a bare family name ("gemini", " Gemini "), not a model ID.
func bareModelFamily(model string) (string, bool) {
	family := strings.ToLower(strings.TrimSpace(model))
	return family, slices.Contains(modelFamilies, family)
}

// nativeModelFamily is the family the agent runs by default: agy Gemini, Codex GPT, Claude Code Claude; "" for any
// other agent (a gateway, a runtime of its own).
func nativeModelFamily(agent string) string {
	switch agent {
	case "agy":
		return "gemini"
	case "codex":
		return "gpt"
	case "claude":
		return "claude"
	}
	return ""
}

// familyFit is what a bare family name stands for on one launcher (familyModelOn).
type familyFit struct {
	id       string   // the launcher's model of the family (the family name itself where it lists that); "" for none
	known    bool     // the launcher's list (the node's, or the manager's for a managed launcher) was at hand
	declared []string // what the launcher lists, for a refusal
	other    bool     // a managed launcher's own default model is of another family
}

// familyModelOn resolves a bare family name on launcher on machine, in this order: the entry the node's list has under
// that very name; the list's default when it is of the family; a Persona-managed launcher's (or channel alias's) own
// default model of the family; the first model of the family the node's list has; the first one the managed launcher
// declares. The managed launcher's are at hand on the manager without asking the node, so a list the node cannot read
// (agy answers none on some paths, launcher_models.go) still names one.
func (s *Service) familyModelOn(ctx context.Context, machine, launcher, model, family string) familyFit {
	var fit familyFit
	of := func(id string) bool {
		_, bare := bareModelFamily(id) // a launcher that names a family as its model names no model
		return !bare && proto.ModelFamily(proto.ChannelModel{}, id) == family
	}
	if set := s.launcherModelSet(ctx, machine, launcher); set != nil {
		fit.known = true
		// a copy: the cache owns its slice, and the managed launcher's own models are appended to it below
		fit.declared = slices.Clone(s.declaredLauncherModels(ctx, machine, launcher))
		if i := slices.IndexFunc(fit.declared, func(d string) bool { return strings.EqualFold(d, strings.TrimSpace(model)) }); i >= 0 {
			fit.id = fit.declared[i] // listed under the family name itself: that entry, as the launcher spells it
			return fit
		}
		if _, def := s.launcherModelResolution(ctx, machine, launcher); of(def) {
			fit.id = def
			return fit
		}
	}
	l, managed := s.managedNamed(ctx, launcher)
	if managed && l.Model != "" {
		if of(l.Model) {
			fit.id = l.Model
			return fit
		}
		_, bare := bareModelFamily(l.Model)
		fit.other = !bare && proto.ModelFamily(proto.ChannelModel{}, l.Model) != ""
	}
	if i := slices.IndexFunc(fit.declared, of); i >= 0 {
		fit.id = fit.declared[i]
		return fit
	}
	if !managed {
		return fit
	}
	for _, m := range l.Models {
		if m.ID == "" {
			continue
		}
		fit.known = true
		fit.declared = append(fit.declared, m.ID)
		if fit.id == "" && of(m.ID) {
			fit.id = m.ID
		}
	}
	return fit
}

// fitStartModel holds the model in params to params' launcher on m, as fitLauncher left it (agent is what that
// launcher runs there). A bare family name, whoever chose it, becomes a model of that launcher or its default, or is
// refused (fitFamilyModel). Any other model is held only when it is own's (the caller's), and checked against the list
// only when that is already at hand, so an ordinary start asks its computer nothing more.
func (s *Service) fitStartModel(ctx context.Context, m Device, own startPick, agent startAgent, params map[string]any) error {
	model, _ := params["model"].(string)
	launcher, _ := params["launcher"].(string)
	if launcher == "" || strings.TrimSpace(model) == "" {
		return nil
	}
	if family, ok := bareModelFamily(model); ok {
		return s.fitFamilyModel(ctx, m, launcher, agent, model, family, params)
	}
	if own.model == "" || model != own.model {
		return nil
	}
	family := proto.ModelFamily(proto.ChannelModel{}, model)
	if family == "" {
		return nil // a model of no family the hub can tell: the launcher decides
	}
	declared, known := s.cachedLauncherModels(ctx, m.ID, launcher)
	if !known {
		return nil
	}
	if _, ok := s.resolveLauncherModel(ctx, m.ID, launcher, model); ok {
		return nil
	}
	if refusesFamily(declared, family) {
		return modelNotOnLauncher(m, launcher, model, declared)
	}
	return nil
}

// fitFamilyModel puts the launcher's model of family in place of model (a bare family name) in params, or leaves the
// model out where the launcher's own default runs that family. It refuses the start where the name is known to fail:
// the launcher's list says what it runs and has nothing of the family, or its agent is one whose CLI takes no family
// name (agy, Codex, Claude Code: "Unknown model ID"). Any other agent with nothing to go on (a runtime that matches a
// typed name itself, such as pi's) is handed the name as before.
func (s *Service) fitFamilyModel(ctx context.Context, m Device, launcher string, agent startAgent, model, family string, params map[string]any) error {
	fit := s.familyModelOn(ctx, m.ID, launcher, model, family)
	kind := cmp.Or(agent.agent, builtinLauncherAgent(launcher))
	switch {
	case fit.id != "":
		setFittedModel(params, model, fit.id)
		return nil
	case refusesFamily(fit.declared, family):
	case !fit.other && nativeModelFamily(kind) == family:
		setFittedModel(params, model, "") // the launcher's own default, of that very family
		return nil
	case !fit.other && nativeModelFamily(kind) == "":
		return nil // an agent the hub cannot speak for: it decides, as before
	}
	return modelNotOnLauncher(m, launcher, model, fit.declared)
}

// holdFamilyModel is fitFamilyModel for a start that goes out without a launcher fit of its own (a2a_send's new Agent,
// dispatch_start, a task's successor and the launcher repair Agent, after Model configuration filled what it left open): a bare family name in params becomes the launcher's model of
// that family, or is left out for its default, or the start is refused; anything else is left as it is.
func (s *Service) holdFamilyModel(ctx context.Context, m Device, params map[string]any) error {
	model, _ := params["model"].(string)
	family, bare := bareModelFamily(model)
	launcher, _ := params["launcher"].(string)
	if !bare || launcher == "" {
		return nil
	}
	return s.fitFamilyModel(ctx, m, launcher, startAgent{agent: s.launcherAgent(ctx, m.ID, launcher)}, model, family, params)
}

// builtinLauncherAgent is the agent a built-in launcher name runs ("" for any other name).
func builtinLauncherAgent(launcher string) string {
	switch launcher {
	case "claude", "codex", "agy":
		return launcher
	}
	return ""
}

// setFittedModel puts id in place of model in params ("" leaves the model out: the launcher's default), and in
// explicit_model where that named the same model.
func setFittedModel(params map[string]any, model, id string) {
	explicit, _ := params["explicit_model"].(string)
	sameExplicit := explicit != "" && strings.EqualFold(strings.TrimSpace(explicit), strings.TrimSpace(model))
	if id == "" {
		delete(params, "model")
		if sameExplicit {
			delete(params, "explicit_model")
		}
		return
	}
	params["model"] = id
	if sameExplicit {
		params["explicit_model"] = id
	}
}

// refusesFamily: the list says what it runs (every model it lists is of a family) and none is family's.
func refusesFamily(declared []string, family string) bool {
	return len(declared) > 0 && !slices.ContainsFunc(declared, func(d string) bool {
		f := proto.ModelFamily(proto.ChannelModel{}, d)
		return f == "" || f == family
	})
}

// modelNotOnLauncher refuses model on launcher on m, naming the models it lists.
func modelNotOnLauncher(m Device, launcher, model string, declared []string) error {
	return i18n.Err("assistant-tasks.model_not_on_launcher", i18n.Args{
		"launcher": launcher, "model": strings.TrimSpace(model), "machine": firstNonEmpty(m.Name, m.ID), "models": fitModelList(declared),
	})
}

// resolveCandidateModel is resolveLauncherModel for a tier's candidate (chooseTierCandidate, keepTierCandidate): a
// bare family name stands for the launcher's model of that family. A list that can't be read, or names models of no
// family the hub can tell, keeps it for the start's own fit (fitStartModel), which knows the launcher's agent; a list
// that says what it runs and has no model of the family does not offer it.
func (s *Service) resolveCandidateModel(ctx context.Context, machine, launcher, model string) (string, bool) {
	family, ok := bareModelFamily(model)
	if !ok {
		return s.resolveLauncherModel(ctx, machine, launcher, model)
	}
	fit := s.familyModelOn(ctx, machine, launcher, model, family)
	switch {
	case fit.id != "":
		return fit.id, true
	case !fit.known, !fit.other && !refusesFamily(fit.declared, family):
		return model, true // the start's fit names the model or refuses it, knowing the launcher's agent
	}
	return "", false
}

// cachedLauncherModels is the launcher's declared list on machine when it was read a few minutes ago at most (as
// declaredLauncherModels), without asking the node; false when it is not at hand.
func (s *Service) cachedLauncherModels(ctx context.Context, machine, launcher string) ([]string, bool) {
	key := launcherModelCacheKey(ctx, machine, launcher)
	c := &s.models
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.cacheAt == nil || time.Since(c.cacheAt[key]) >= 5*time.Minute || len(c.declared[key]) == 0 {
		return nil, false
	}
	return c.declared[key], true
}

// fitModelList is declared for a refusal: each model once, at most fitModelListMax, "—" for none.
func fitModelList(declared []string) string {
	var out []string
	for _, d := range declared {
		if d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return "—"
	}
	if len(out) > fitModelListMax {
		out = append(out[:fitModelListMax], "…")
	}
	return strings.Join(out, ", ")
}
