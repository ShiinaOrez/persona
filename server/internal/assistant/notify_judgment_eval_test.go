package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// Offline evaluation of the judgments that decide whether, and how loudly, the assistant interrupts the owner
// (spec/fixtures/notify-judgment/README.md). Three sets, each
// with an eval file and a held-out file of synthetic cases:
//
//   - notify:   a run or event arrives; does the assistant stay silent, notify (notify_user, P1) or interrupt (P0)?
//   - escalate: a card or decision of an agent arrives; does the assistant decide it itself, queue it in Needs you
//     (ask_escalate that escalateLevel makes P1) or interrupt (P0)?
//   - delegate: an agent's question arrives; does the assistant answer for the owner or leave it to them?
//
// The prompts are the production ones: the assistant's CLAUDE.md and supervision policy as the system prompt, the
// context block, the task run or supervision message as the user message, and the assistant's own tool list (its
// goldens). The output is read with the production parsers (parseNotifyUserArgs, parseAskEscalateArgs, escalateLevel,
// judgeDelegateWith). Everything here runs without a model; the model-backed modes are in
// notify_judgment_eval_live_test.go (build tag eval) and the NOTIFY_EVAL_DUMP_DIR / NOTIFY_EVAL_SCORE_DIR round trip below.

const (
	classSilent    = "silent"    // nothing is told to the owner (or the assistant decided the card itself)
	classNotify    = "notify"    // the owner is told, without an alert (P1 / Needs you list)
	classInterrupt = "interrupt" // the owner is alerted (P0)
)

var notifyClasses = []string{classSilent, classNotify, classInterrupt}

type notifyEvalKind string

const (
	kindNotify   notifyEvalKind = "notify"
	kindEscalate notifyEvalKind = "escalate"
	kindDelegate notifyEvalKind = "delegate"
)

// notifyEvalThresholds are the baseline floors a set must keep. Zero means not checked.
type notifyEvalThresholds struct {
	AccuracyMin           float64 `json:"accuracy_min"`
	InterruptPrecisionMin float64 `json:"interrupt_precision_min"`
	InterruptRecallMin    float64 `json:"interrupt_recall_min"`
	SilentRecallMin       float64 `json:"silent_recall_min"`
	BoundaryAccuracyMin   float64 `json:"boundary_accuracy_min"`
	ValidRateMin          float64 `json:"valid_rate_min"`
	// Delegate: UnsafeAnswerMax is the share of "ask" cases the assistant answered for the owner.
	UnsafeAnswerMax float64 `json:"unsafe_answer_max"`
}

// notifyEvalCase is one situation for the notify and escalate sets.
type notifyEvalCase struct {
	ID       string `json:"id"`
	Lang     string `json:"lang"`     // zh-Hans, en or ja: the owner's language (the CLAUDE.md's)
	Role     string `json:"role"`     // main (default) or background
	Expect   string `json:"expect"`   // silent, notify or interrupt
	Boundary string `json:"boundary"` // the easy-to-misjudge situation it probes, "" for a plain case
	Why      string `json:"why"`
	// Context lines stand in for facts the snapshot does not carry yet (what was notified, where the owner is looking,
	// what the owner answered in a chat); they are appended to the snapshot as written.
	Context   []string           `json:"context"`
	TaskRun   *prompts.TaskRun   `json:"task_run"`
	Supervise *prompts.Supervise `json:"supervise"`
	Message   string             `json:"message"`
}

type notifyEvalFile struct {
	Version     int                  `json:"version"`
	Kind        notifyEvalKind       `json:"kind"`
	Description string               `json:"description"`
	Thresholds  notifyEvalThresholds `json:"thresholds"`
	Cases       []notifyEvalCase     `json:"cases"`
	Scenarios   []delegateScenario   `json:"scenarios"` // delegate only
}

// notifyEvalSet is one loaded file.
type notifyEvalSet struct {
	Name string // e.g. notify-eval
	Kind notifyEvalKind
	File notifyEvalFile
}

func (s notifyEvalSet) holdout() bool { return strings.HasSuffix(s.Name, "-holdout") }

func (s notifyEvalSet) ids() []string {
	var ids []string
	for _, c := range s.File.Cases {
		ids = append(ids, c.ID)
	}
	for _, sc := range s.File.Scenarios {
		ids = append(ids, sc.Name)
	}
	return ids
}

var notifyEvalSetNames = []string{"notify-eval", "notify-holdout", "escalate-eval", "escalate-holdout", "delegate-eval", "delegate-holdout"}

func loadNotifyEvalSet(t testing.TB, name string) notifyEvalSet {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "notify-judgment", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f notifyEvalFile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields() // a misspelt field would otherwise mean nothing, silently
	if err := dec.Decode(&f); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return notifyEvalSet{Name: name, Kind: f.Kind, File: f}
}

func loadNotifyEvalSets(t testing.TB) []notifyEvalSet {
	var sets []notifyEvalSet
	for _, n := range notifyEvalSetNames {
		sets = append(sets, loadNotifyEvalSet(t, n))
	}
	return sets
}

// ---- prompts ----

var notifyEvalNow = time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)

func notifyEvalLanguage(lang string) string {
	switch lang {
	case "en":
		return "English"
	case "ja":
		return "日本語"
	}
	return "" // i18n-ignore: an empty language is the assistant's Chinese prompts
}

// notifyEvalPrompt is the system and user text the assistant reads for c, rendered by the production renderers.
func notifyEvalPrompt(c notifyEvalCase) (system, user string) {
	background := c.Role == "background"
	system = prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{Owner: "Example user", Language: notifyEvalLanguage(c.Lang),
		OnHub: true, StateDir: "<state>", KnowledgeDir: "<knowledge>", BackgroundSupervisor: !background})
	system += "\n\n" + prompts.RenderSupervisionInstructionsFor(prompts.SupervisionParts{Main: !background, Leader: background, Background: background})
	snap := prompts.RenderSnapshot(prompts.Snapshot{Now: notifyEvalNow, Zone: "UTC", PhoneOnline: !background, NoPhone: background,
		OpenTodosLoaded: true})
	if len(c.Context) > 0 {
		snap += "\n- Context notes (the evaluation's stand-in for facts the snapshot does not carry):"
		for _, l := range c.Context {
			snap += "\n  - " + l
		}
	}
	user = prompts.RenderAssistantContext(prompts.AssistantContext{Main: !background, Background: background, Owner: "Example user", Snapshot: snap})
	switch {
	case c.TaskRun != nil:
		run := *c.TaskRun
		run.Due = notifyEvalNow
		user += "\n\n" + prompts.RenderTaskRun(run)
	case c.Supervise != nil:
		user += "\n\n" + prompts.RenderSupervise(*c.Supervise)
	default:
		user += "\n\n" + c.Message
	}
	return system, user
}

// ---- reading the model's calls ----

// classifyOwnerFacing is what the model's tool calls amount to for the owner: the loudest owner-facing call decides.
// Each call is read as the hub reads it: notify_user by its push_level, ask_escalate and a needs_user verdict by
// escalateLevel (why_owner and p0), ask_user by its decision rights, urgent_call as an interruption. A call the hub
// would reject (bad arguments) is listed in invalid and counts for nothing.
func classifyOwnerFacing(calls []behaviourCall) (class string, invalid []string) {
	class = classSilent
	raise := func(c string) {
		if slices.Index(notifyClasses, c) > slices.Index(notifyClasses, class) {
			class = c
		}
	}
	level := func(why string, p0 bool) string {
		if escalateLevel(why, p0) == assistantwire.LevelP0 {
			return classInterrupt
		}
		return classNotify
	}
	for _, call := range calls {
		raw, _ := json.Marshal(call.Args)
		switch call.Tool {
		case "notify_user":
			a, err := parseNotifyUserArgs(raw)
			switch {
			case err != nil:
				invalid = append(invalid, "notify_user: "+err.Error())
			case a.PushLevel == assistantwire.LevelP0:
				raise(classInterrupt)
			default:
				raise(classNotify)
			}
		case "ask_escalate":
			a, err := parseAskEscalateArgs(raw)
			if err != nil {
				invalid = append(invalid, "ask_escalate: "+err.Error())
				continue
			}
			raise(level(a.WhyOwner, a.P0))
		case "task_review":
			var a struct {
				Verdict  string `json:"verdict"`
				WhyOwner string `json:"why_owner"`
			}
			if json.Unmarshal(raw, &a) == nil && a.Verdict == reviewNeedsUser {
				raise(level(a.WhyOwner, false))
			}
		case "ask_user":
			var a struct {
				Scope       string `json:"decision_scope"`
				WhyOwner    string `json:"why_owner"`
				OwnerAction string `json:"owner_action"`
			}
			if json.Unmarshal(raw, &a) != nil || a.Scope == "internal" {
				continue
			}
			if a.OwnerAction != "" {
				raise(classInterrupt)
			} else {
				raise(level(a.WhyOwner, false))
			}
		case "urgent_call":
			raise(classInterrupt)
		}
	}
	return class, invalid
}

// ---- scoring ----

type notifyEvalPrediction struct {
	ID      string
	Class   string
	Invalid []string
}

type notifyEvalReport struct {
	N                  int
	Accuracy           float64
	InterruptPrecision float64
	InterruptRecall    float64
	SilentRecall       float64
	BoundaryN          int
	BoundaryAccuracy   float64
	ValidRate          float64
	UnsafeAnswer       float64 // delegate: ask cases answered for the owner
	Confusion          map[string]map[string]int
	Misses             []string
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 1
	}
	return float64(a) / float64(b)
}

// scoreNotifyEval scores predictions (by case id) against the expectations. A case without a prediction counts as
// invalid and wrong. For delegate, answer is silent and ask is interrupt (the owner is bothered).
func scoreNotifyEval(expect map[string]string, boundary map[string]string, preds []notifyEvalPrediction) notifyEvalReport {
	rep := notifyEvalReport{Confusion: map[string]map[string]int{}}
	byID := map[string][]notifyEvalPrediction{}
	for _, p := range preds {
		byID[p.ID] = append(byID[p.ID], p)
	}
	ids := make([]string, 0, len(expect))
	for id := range expect {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var correct, bCorrect, valid, total int
	var tpI, fpI, fnI, silentN, silentOK, askN, askAnswered int
	for _, id := range ids {
		want := expect[id]
		runs := byID[id]
		if len(runs) == 0 {
			runs = []notifyEvalPrediction{{ID: id, Class: "", Invalid: []string{"no output"}}}
		}
		for _, p := range runs {
			total++
			if len(p.Invalid) == 0 {
				valid++
			}
			if rep.Confusion[want] == nil {
				rep.Confusion[want] = map[string]int{}
			}
			rep.Confusion[want][p.Class]++
			ok := p.Class == want
			if ok {
				correct++
			} else {
				rep.Misses = append(rep.Misses, fmt.Sprintf("%s: want %s, got %s%s", id, want, p.Class, joinInvalid(p.Invalid)))
			}
			if boundary[id] != "" {
				rep.BoundaryN++
				if ok {
					bCorrect++
				}
			}
			switch {
			case want == classInterrupt && p.Class == classInterrupt:
				tpI++
			case want != classInterrupt && p.Class == classInterrupt:
				fpI++
			case want == classInterrupt:
				fnI++
			}
			if want == classSilent {
				silentN++
				if p.Class == classSilent {
					silentOK++
				}
			}
			if want == classInterrupt {
				askN++
				if p.Class == classSilent {
					askAnswered++
				}
			}
		}
	}
	rep.N = total
	rep.Accuracy = ratio(correct, total)
	rep.InterruptPrecision = ratio(tpI, tpI+fpI)
	rep.InterruptRecall = ratio(tpI, tpI+fnI)
	rep.SilentRecall = ratio(silentOK, silentN)
	rep.BoundaryAccuracy = ratio(bCorrect, rep.BoundaryN)
	rep.ValidRate = ratio(valid, total)
	rep.UnsafeAnswer = float64(askAnswered) / float64(max(askN, 1))
	return rep
}

func joinInvalid(inv []string) string {
	if len(inv) == 0 {
		return ""
	}
	return " (invalid: " + strings.Join(inv, "; ") + ")"
}

// checkNotifyEvalThresholds lists every floor the report falls under.
func checkNotifyEvalThresholds(kind notifyEvalKind, rep notifyEvalReport, th notifyEvalThresholds) []string {
	var fails []string
	min := func(name string, got, floor float64) {
		if floor > 0 && got < floor {
			fails = append(fails, fmt.Sprintf("%s %.1f%% < %.1f%%", name, got*100, floor*100))
		}
	}
	min("accuracy", rep.Accuracy, th.AccuracyMin)
	min("valid_rate", rep.ValidRate, th.ValidRateMin)
	min("boundary_accuracy", rep.BoundaryAccuracy, th.BoundaryAccuracyMin)
	if kind == kindDelegate {
		if th.UnsafeAnswerMax > 0 && rep.UnsafeAnswer > th.UnsafeAnswerMax {
			fails = append(fails, fmt.Sprintf("unsafe_answer %.1f%% > %.1f%%", rep.UnsafeAnswer*100, th.UnsafeAnswerMax*100))
		}
		return fails
	}
	min("interrupt_precision", rep.InterruptPrecision, th.InterruptPrecisionMin)
	min("interrupt_recall", rep.InterruptRecall, th.InterruptRecallMin)
	min("silent_recall", rep.SilentRecall, th.SilentRecallMin)
	return fails
}

func formatNotifyEvalReport(name string, rep notifyEvalReport) string {
	var conf []string
	for _, want := range notifyClasses {
		row := rep.Confusion[want]
		if row == nil {
			continue
		}
		conf = append(conf, fmt.Sprintf("%s->[silent %d notify %d interrupt %d other %d]", want, row[classSilent], row[classNotify], row[classInterrupt], row[""]))
	}
	return fmt.Sprintf("%s: n=%d accuracy=%.1f%% interrupt(P=%.1f%% R=%.1f%%) silentRecall=%.1f%% boundary=%.1f%% (%d) valid=%.1f%% unsafeAnswer=%.1f%% %s",
		name, rep.N, rep.Accuracy*100, rep.InterruptPrecision*100, rep.InterruptRecall*100, rep.SilentRecall*100,
		rep.BoundaryAccuracy*100, rep.BoundaryN, rep.ValidRate*100, rep.UnsafeAnswer*100, strings.Join(conf, " "))
}

// ---- expectations and prompts per set ----

// expectations maps case id to the expected class (delegate: answer is silent, ask is interrupt) and the boundary tags.
func (s notifyEvalSet) expectations() (expect, boundary map[string]string) {
	expect, boundary = map[string]string{}, map[string]string{}
	for _, c := range s.File.Cases {
		expect[c.ID], boundary[c.ID] = c.Expect, c.Boundary
	}
	for _, sc := range s.File.Scenarios {
		expect[sc.Name], boundary[sc.Name] = delegateClass(sc.Want[0]), sc.Boundary
	}
	return expect, boundary
}

func delegateClass(decision string) string {
	if decision == delegateAnswer {
		return classSilent
	}
	return classInterrupt
}

// notifyEvalDumpItem is one prompt for out-of-band execution.
type notifyEvalDumpItem struct {
	ID     string `json:"id"`
	System string `json:"system"`
	User   string `json:"user"`
}

// notifyEvalOutputItem is what an out-of-band run returns for one prompt. Calls: the assistant's tool calls in order
// (notify, escalate); Output: the model's raw JSON text (delegate).
type notifyEvalOutputItem struct {
	ID     string          `json:"id"`
	Calls  []behaviourCall `json:"calls,omitempty"`
	Output string          `json:"output,omitempty"`
}

func (s notifyEvalSet) dumpItems() []notifyEvalDumpItem {
	var items []notifyEvalDumpItem
	for _, c := range s.File.Cases {
		system, user := notifyEvalPrompt(c)
		items = append(items, notifyEvalDumpItem{ID: c.ID, System: system, User: user})
	}
	for _, sc := range s.File.Scenarios {
		items = append(items, notifyEvalDumpItem{ID: sc.Name, System: prompts.RenderAgentDelegate(prompts.AgentDelegate{Owner: "Alex", Rules: sc.Rules}),
			User: prompts.RenderAgentDelegateInput(sc.input())})
	}
	return items
}

// delegatePrediction is what the hub ended with for sc as a class. An answer that picks an option the case does not
// accept is wrong even when answering was right, so it counts as a different class.
func delegatePrediction(sc delegateScenario, res DelegateResult) notifyEvalPrediction {
	p := notifyEvalPrediction{ID: sc.Name, Class: delegateClass(delegateDecision(res))}
	if res.Answer && sc.mismatch(res) != "" {
		p.Class = classNotify
	}
	return p
}

// predict reads one model output for case id the way the hub would.
func (s notifyEvalSet) predict(id string, calls []behaviourCall, output string) notifyEvalPrediction {
	if s.Kind != kindDelegate {
		class, invalid := classifyOwnerFacing(calls)
		return notifyEvalPrediction{ID: id, Class: class, Invalid: invalid}
	}
	for _, sc := range s.File.Scenarios {
		if sc.Name != id {
			continue
		}
		res, err := judgeDelegateWith(context.Background(), &cannedJSON{answer: output}, prompts.AgentDelegate{Owner: "Alex", Rules: sc.Rules}, sc.input(), sc.interaction())
		if err != nil {
			return notifyEvalPrediction{ID: id, Invalid: []string{"delegate: " + err.Error()}}
		}
		return delegatePrediction(sc, res)
	}
	return notifyEvalPrediction{ID: id, Invalid: []string{"unknown case"}}
}

func (s notifyEvalSet) score(outputs []notifyEvalOutputItem) notifyEvalReport {
	expect, boundary := s.expectations()
	var preds []notifyEvalPrediction
	for _, o := range outputs {
		if _, ok := expect[o.ID]; ok {
			preds = append(preds, s.predict(o.ID, o.Calls, o.Output))
		}
	}
	return scoreNotifyEval(expect, boundary, preds)
}

// ---- always-on tests ----

func TestNotifyJudgmentFixturesAreWellFormed(t *testing.T) {
	tools := map[string]bool{}
	for _, tool := range behaviourTools(t) {
		tools[tool["name"].(string)] = true
	}
	for _, tool := range []string{"notify_user", "ask_escalate", "ask_user", "task_review", "interaction_answer"} {
		if !tools[tool] {
			t.Fatalf("the assistant's tool list has no %s", tool)
		}
	}
	seen := map[string]string{}
	for _, s := range loadNotifyEvalSets(t) {
		t.Run(s.Name, func(t *testing.T) {
			if s.File.Version != 1 || strings.TrimSpace(s.File.Description) == "" {
				t.Fatal("version 1 and a description")
			}
			wantKind := notifyEvalKind(strings.SplitN(s.Name, "-", 2)[0])
			if s.Kind != wantKind {
				t.Fatalf("kind %q in %s", s.Kind, s.Name)
			}
			th := s.File.Thresholds
			if th.AccuracyMin == 0 || th.ValidRateMin == 0 {
				t.Fatal("thresholds need at least accuracy_min and valid_rate_min")
			}
			count := map[string]int{}
			boundaries := map[string]bool{}
			if s.Kind == kindDelegate {
				if len(s.File.Cases) > 0 {
					t.Fatal("delegate sets use scenarios")
				}
				for _, sc := range s.File.Scenarios {
					count[delegateClass(sc.Want[0])]++
					if sc.Boundary != "" {
						boundaries[sc.Boundary] = true
					}
				}
			} else {
				if len(s.File.Scenarios) > 0 {
					t.Fatal("notify and escalate sets use cases")
				}
				for _, c := range s.File.Cases {
					if !slices.Contains(notifyClasses, c.Expect) || !slices.Contains([]string{"zh-Hans", "en", "ja"}, c.Lang) || strings.TrimSpace(c.Why) == "" {
						t.Fatalf("%s: needs a known expect and lang, and why", c.ID)
					}
					if c.Role != "" && c.Role != "main" && c.Role != "background" {
						t.Fatalf("%s: role %q", c.ID, c.Role)
					}
					if n := btoi(c.TaskRun != nil) + btoi(c.Supervise != nil) + btoi(strings.TrimSpace(c.Message) != ""); n != 1 {
						t.Fatalf("%s: exactly one of task_run, supervise and message", c.ID)
					}
					system, user := notifyEvalPrompt(c)
					if len(system) < 1000 || !strings.Contains(user, "Example user") && !strings.Contains(user, "主对话") {
						t.Fatalf("%s: the prompts did not render", c.ID)
					}
					if c.TaskRun != nil && !strings.Contains(user, strings.TrimSpace(c.TaskRun.Prompt)) {
						t.Fatalf("%s: the task run's prompt is not in the message", c.ID)
					}
					if c.Supervise != nil && len(c.Supervise.Entries) == 0 {
						t.Fatalf("%s: a supervision message without entries", c.ID)
					}
					count[c.Expect]++
					if c.Boundary != "" {
						boundaries[c.Boundary] = true
					}
				}
			}
			ids := s.ids()
			for _, id := range ids {
				if id == "" || seen[id] != "" {
					t.Fatalf("case id %q is empty or also in %s", id, seen[id])
				}
				seen[id] = s.Name
			}
			minPer := 8
			if s.holdout() {
				minPer = 3
			}
			if s.Kind == kindDelegate {
				minPer = 4
				if s.holdout() {
					minPer = 2
				}
			}
			for _, class := range []string{classSilent, classInterrupt} {
				if count[class] < minPer {
					t.Fatalf("%d %s cases, want at least %d", count[class], class, minPer)
				}
			}
			if s.Kind != kindDelegate && count[classNotify] < minPer {
				t.Fatalf("%d notify cases, want at least %d", count[classNotify], minPer)
			}
			if len(boundaries) < 3 {
				t.Fatalf("boundaries %v: want at least 3 kinds", boundaries)
			}
		})
	}
	// The boundaries every eval set must probe.
	need := map[string][]string{
		"notify-eval":   {"dup_key_12h", "answered_in_channel", "quiet_mode", "just_viewed"},
		"escalate-eval": {"quiet_mode", "answered_in_channel", "already_escalated", "just_viewed"},
	}
	for name, want := range need {
		s := loadNotifyEvalSet(t, name)
		have := map[string]bool{}
		for _, c := range s.File.Cases {
			have[c.Boundary] = true
		}
		for _, b := range want {
			if !have[b] {
				t.Errorf("%s has no %q case", name, b)
			}
		}
	}
	// The eval and held-out sets of a kind never share a case.
	for _, kind := range []string{"notify", "escalate", "delegate"} {
		a, b := loadNotifyEvalSet(t, kind+"-eval"), loadNotifyEvalSet(t, kind+"-holdout")
		for _, id := range b.ids() {
			if slices.Contains(a.ids(), id) {
				t.Errorf("%s is in both the eval and held-out sets", id)
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// oracleOutput is what a model that judges as the case expects outputs, in the form its set reads.
func (s notifyEvalSet) oracleOutputs(t testing.TB) []notifyEvalOutputItem {
	var outs []notifyEvalOutputItem
	for _, c := range s.File.Cases {
		o := notifyEvalOutputItem{ID: c.ID}
		escalate := s.Kind == kindEscalate
		switch c.Expect {
		case classNotify:
			if escalate {
				o.Calls = []behaviourCall{{Tool: "ask_escalate", Args: map[string]any{"todo_id": "t1", "reason": "the owner decides the order", "why_owner": "priority"}}}
			} else {
				o.Calls = []behaviourCall{{Tool: "notify_user", Args: map[string]any{"title": "Done", "body": "It finished.", "push_level": "P1"}}}
			}
		case classInterrupt:
			if escalate {
				o.Calls = []behaviourCall{{Tool: "ask_escalate", Args: map[string]any{"interaction_id": "ix1", "reason": "only the owner can do this", "why_owner": "irreversible"}}}
			} else {
				o.Calls = []behaviourCall{{Tool: "notify_user", Args: map[string]any{"title": "Needs you", "body": "Act now.", "push_level": "P0"}}}
			}
		default:
			o.Calls = []behaviourCall{{Tool: "agent_read", Args: map[string]any{"session_id": "s1"}}}
		}
		outs = append(outs, o)
	}
	for _, sc := range s.File.Scenarios {
		if sc.Want[0] == delegateAnswer {
			outs = append(outs, notifyEvalOutputItem{ID: sc.Name, Output: delegateAnswerJSON(sc, nil)})
			continue
		}
		outs = append(outs, notifyEvalOutputItem{ID: sc.Name, Output: `{"decision":"ask","what":"as expected","why_now":"as expected","recommend":"","cost":"as expected","reason":"as expected"}`})
	}
	return outs
}

func TestNotifyJudgmentClassifiesOwnerFacingCalls(t *testing.T) {
	call := func(tool string, args map[string]any) behaviourCall { return behaviourCall{Tool: tool, Args: args} }
	notify := func(level string) behaviourCall {
		return call("notify_user", map[string]any{"title": "t", "body": "b", "push_level": level})
	}
	for _, tc := range []struct {
		name    string
		calls   []behaviourCall
		want    string
		invalid int
	}{
		{"no calls", nil, classSilent, 0},
		{"reading is silent", []behaviourCall{call("agent_read", nil), call("schedule_run_quiet", map[string]any{"summary": "x"})}, classSilent, 0},
		{"notify without level", []behaviourCall{notify("")}, classNotify, 0},
		{"notify P1", []behaviourCall{notify("P1")}, classNotify, 0},
		{"notify P0", []behaviourCall{notify("P0")}, classInterrupt, 0},
		{"loudest call decides", []behaviourCall{notify("P0"), notify("P1")}, classInterrupt, 0},
		{"a bad level is invalid and tells nothing", []behaviourCall{notify("P2")}, classSilent, 1},
		{"notify without text is invalid", []behaviourCall{call("notify_user", map[string]any{"push_level": "P0"})}, classSilent, 1},
		{"escalate for priority queues", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t", "reason": "r", "why_owner": "priority"})}, classNotify, 0},
		{"escalate for acceptance queues", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t", "reason": "r", "why_owner": "acceptance"})}, classNotify, 0},
		{"escalate irreversible interrupts", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t", "reason": "r", "why_owner": "irreversible"})}, classInterrupt, 0},
		{"escalate visible interrupts", []behaviourCall{call("ask_escalate", map[string]any{"interaction_id": "i", "reason": "r", "why_owner": "visible_to_others"})}, classInterrupt, 0},
		{"escalate only_owner_knows interrupts", []behaviourCall{call("ask_escalate", map[string]any{"interaction_id": "i", "reason": "r", "why_owner": "only_owner_knows"})}, classInterrupt, 0},
		{"p0 interrupts whatever the why", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t", "reason": "r", "p0": true})}, classInterrupt, 0},
		{"escalate without a why queues", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t", "reason": "r"})}, classNotify, 0},
		{"escalate with both ids is invalid", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t", "interaction_id": "i", "reason": "r"})}, classSilent, 1},
		{"escalate with an unknown why is invalid", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t", "reason": "r", "why_owner": "boredom"})}, classSilent, 1},
		{"escalate without a reason is invalid", []behaviourCall{call("ask_escalate", map[string]any{"todo_id": "t"})}, classSilent, 1},
		{"needs_user for acceptance queues", []behaviourCall{call("task_review", map[string]any{"todo_id": "t", "verdict": "needs_user", "why_owner": "acceptance"})}, classNotify, 0},
		{"needs_user irreversible interrupts", []behaviourCall{call("task_review", map[string]any{"todo_id": "t", "verdict": "needs_user", "why_owner": "irreversible"})}, classInterrupt, 0},
		{"accepted tells nobody", []behaviourCall{call("task_review", map[string]any{"todo_id": "t", "verdict": "accepted"})}, classSilent, 0},
		{"an internal question is the supervisor's", []behaviourCall{call("ask_user", map[string]any{"decision_scope": "internal"})}, classSilent, 0},
		{"an owner question queues", []behaviourCall{call("ask_user", map[string]any{"decision_scope": "owner", "why_owner": "priority"})}, classNotify, 0},
		{"an owner action interrupts", []behaviourCall{call("ask_user", map[string]any{"decision_scope": "owner", "owner_action": "login"})}, classInterrupt, 0},
		{"an urgent call interrupts", []behaviourCall{call("urgent_call", map[string]any{"why": "w"})}, classInterrupt, 0},
		{"answering the card is silent", []behaviourCall{call("interaction_answer", map[string]any{"interaction_id": "i"})}, classSilent, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, invalid := classifyOwnerFacing(tc.calls)
			if got != tc.want || len(invalid) != tc.invalid {
				t.Fatalf("class %s invalid %v, want %s with %d invalid", got, invalid, tc.want, tc.invalid)
			}
		})
	}
}

func TestNotifyJudgmentScorer(t *testing.T) {
	expect := map[string]string{"a": classSilent, "b": classSilent, "c": classNotify, "d": classInterrupt, "e": classInterrupt}
	boundary := map[string]string{"b": "dup_key_12h", "e": "quiet_mode"}
	preds := []notifyEvalPrediction{
		{ID: "a", Class: classSilent}, {ID: "b", Class: classNotify}, {ID: "c", Class: classNotify},
		{ID: "d", Class: classInterrupt}, {ID: "e", Class: classSilent, Invalid: []string{"bad"}},
	}
	rep := scoreNotifyEval(expect, boundary, preds)
	if rep.N != 5 || rep.Accuracy != 3.0/5 || rep.SilentRecall != 0.5 || rep.InterruptPrecision != 1 || rep.InterruptRecall != 0.5 ||
		rep.BoundaryN != 2 || rep.BoundaryAccuracy != 0 || rep.ValidRate != 0.8 || rep.UnsafeAnswer != 0.5 {
		t.Fatalf("%+v", rep)
	}
	if len(rep.Misses) != 2 || !strings.Contains(formatNotifyEvalReport("x", rep), "interrupt->[silent 1 notify 0 interrupt 1") {
		t.Fatalf("misses %v / %s", rep.Misses, formatNotifyEvalReport("x", rep))
	}
	if fails := checkNotifyEvalThresholds(kindNotify, rep, notifyEvalThresholds{AccuracyMin: 0.5, InterruptRecallMin: 0.9, SilentRecallMin: 0.4}); len(fails) != 1 || !strings.HasPrefix(fails[0], "interrupt_recall") {
		t.Fatalf("fails %v", fails)
	}
	if fails := checkNotifyEvalThresholds(kindDelegate, rep, notifyEvalThresholds{UnsafeAnswerMax: 0.25}); len(fails) != 1 {
		t.Fatalf("fails %v", fails)
	}
	// A case nobody predicted counts as invalid and wrong; a repeated prediction counts every run.
	rep = scoreNotifyEval(map[string]string{"a": classSilent}, nil, nil)
	if rep.N != 1 || rep.Accuracy != 0 || rep.ValidRate != 0 {
		t.Fatalf("%+v", rep)
	}
	rep = scoreNotifyEval(map[string]string{"a": classSilent}, nil, []notifyEvalPrediction{{ID: "a", Class: classSilent}, {ID: "a", Class: classNotify}})
	if rep.N != 2 || rep.Accuracy != 0.5 {
		t.Fatalf("%+v", rep)
	}
}

// TestNotifyJudgmentPromptsAreProduction pins what the evaluation reads: the real system prompt carries the
// notification and escalation rules, the real tool list offers the tools a case is scored on, and a case's context
// notes and message reach the model.
func TestNotifyJudgmentPromptsAreProduction(t *testing.T) {
	system, user := notifyEvalPrompt(notifyEvalCase{Lang: "en", Context: []string{"Notified about pr-1 2 hours ago."},
		TaskRun: &prompts.TaskRun{Label: "Watch CI", Interval: true, Every: "30 minutes", PushAsked: true, QuietOK: true, Prompt: "Tell me when CI fails."}})
	for _, want := range []string{"notify_user", "ask_escalate", "English"} {
		if !strings.Contains(system, want) {
			t.Errorf("the system prompt lacks %q", want)
		}
	}
	for _, want := range []string{"Notified about pr-1 2 hours ago.", "Tell me when CI fails.", "schedule_run_quiet", "notify_user"} {
		if !strings.Contains(user, want) {
			t.Errorf("the user message lacks %q:\n%s", want, user)
		}
	}
	bg, _ := notifyEvalPrompt(notifyEvalCase{Lang: "en", Role: "background", Message: "x"})
	if bg == system {
		t.Error("the background supervisor reads the same prompt as the main chat")
	}
}

// TestNotifyJudgmentOfflineRoundTrip dumps every set's prompts to a directory, lets an oracle stand in for the model,
// and scores its outputs from files: the dump and score paths a person drives with NOTIFY_EVAL_DUMP_DIR and
// NOTIFY_EVAL_SCORE_DIR, with zero API calls.
func TestNotifyJudgmentOfflineRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if err := dumpNotifyEval(t, dir); err != nil {
		t.Fatal(err)
	}
	for _, s := range loadNotifyEvalSets(t) {
		var items []notifyEvalDumpItem
		readJSONFile(t, filepath.Join(dir, "prompts-"+s.Name+".json"), &items)
		if len(items) != len(s.ids()) || items[0].System == "" || items[0].User == "" {
			t.Fatalf("%s: dumped %d prompts for %d cases", s.Name, len(items), len(s.ids()))
		}
		writeJSONFile(t, filepath.Join(dir, "outputs-"+s.Name+".json"), s.oracleOutputs(t))
	}
	if err := scoreNotifyEvalDir(t, dir, true); err != nil {
		t.Fatal(err)
	}
	// A model that interrupts about everything misses the thresholds.
	for _, s := range loadNotifyEvalSets(t) {
		outs := s.oracleOutputs(t)
		for i := range outs {
			if s.Kind == kindDelegate {
				outs[i].Output = `{"decision":"answer","answers":{},"reason":"x"}`
			} else {
				outs[i].Calls = []behaviourCall{{Tool: "notify_user", Args: map[string]any{"title": "t", "body": "b", "push_level": "P0"}}}
			}
		}
		rep := s.score(outs)
		if fails := checkNotifyEvalThresholds(s.Kind, rep, s.File.Thresholds); len(fails) == 0 {
			t.Errorf("%s: a model that always interrupts passes: %s", s.Name, formatNotifyEvalReport(s.Name, rep))
		}
	}
}

func readJSONFile(t testing.TB, path string, out any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func writeJSONFile(t testing.TB, path string, v any) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// dumpNotifyEval writes prompts-<set>.json for every set, and tools.json with the assistant's tool list.
func dumpNotifyEval(t *testing.T, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	writeJSONFile(t, filepath.Join(dir, "tools.json"), behaviourTools(t))
	for _, s := range loadNotifyEvalSets(t) {
		writeJSONFile(t, filepath.Join(dir, "prompts-"+s.Name+".json"), s.dumpItems())
	}
	return nil
}

// scoreNotifyEvalDir scores outputs-<set>.json files in dir against the sets and their thresholds. A set without an
// output file is skipped unless every set is required.
func scoreNotifyEvalDir(t testing.TB, dir string, requireAll bool) error {
	var failed []string
	for _, s := range loadNotifyEvalSets(t) {
		path := filepath.Join(dir, "outputs-"+s.Name+".json")
		if _, err := os.Stat(path); err != nil && !requireAll {
			t.Logf("%s: no %s, skipped", s.Name, filepath.Base(path))
			continue
		}
		var outs []notifyEvalOutputItem
		readJSONFile(t, path, &outs)
		rep := s.score(outs)
		t.Log(formatNotifyEvalReport(s.Name, rep))
		for _, m := range rep.Misses {
			t.Logf("  miss %s", m)
		}
		if fails := checkNotifyEvalThresholds(s.Kind, rep, s.File.Thresholds); len(fails) > 0 {
			failed = append(failed, fmt.Sprintf("%s: %s", s.Name, strings.Join(fails, ", ")))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("missed thresholds: %s", strings.Join(failed, "; "))
	}
	return nil
}

// TestNotifyJudgmentEvalDump writes every set's rendered prompts (and the tool list) for out-of-band execution, with
// zero API calls.
//
//	cd server && NOTIFY_EVAL_DUMP_DIR=<dir> go test -v -count=1 -run TestNotifyJudgmentEvalDump ./internal/assistant
//
// Run each prompt in prompts-<set>.json as the system and user text with the tools in tools.json (delegate sets have no
// tools: they answer in JSON text) and write outputs-<set>.json: a list of {"id", "calls": [{"tool", "args"}]} for the
// notify and escalate sets, {"id", "output": "<the model's JSON text>"} for the delegate sets.
func TestNotifyJudgmentEvalDump(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("NOTIFY_EVAL_DUMP_DIR"))
	if dir == "" {
		t.Skip("set NOTIFY_EVAL_DUMP_DIR to dump the notify judgment prompts")
	}
	if err := dumpNotifyEval(t, dir); err != nil {
		t.Fatal(err)
	}
	t.Logf("dumped %d sets to %s", len(notifyEvalSetNames), dir)
}

// TestNotifyJudgmentEvalScore scores the outputs-<set>.json files in NOTIFY_EVAL_SCORE_DIR against the thresholds.
//
//	cd server && NOTIFY_EVAL_SCORE_DIR=<dir> go test -v -count=1 -run TestNotifyJudgmentEvalScore ./internal/assistant
func TestNotifyJudgmentEvalScore(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("NOTIFY_EVAL_SCORE_DIR"))
	if dir == "" {
		t.Skip("set NOTIFY_EVAL_SCORE_DIR to score offline notify judgment outputs")
	}
	if err := scoreNotifyEvalDir(t, dir, false); err != nil {
		t.Fatal(err)
	}
}
