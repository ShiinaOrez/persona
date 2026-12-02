package assistant

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestConversationReplyQuestion(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"!42 要不要上线，回『上线』我就按顺序做", true},
		{"Would you like me to publish the update?", true},
		{"Shall I proceed?", true},
		{"続けましょうか？", true},
		{"> Shall I proceed?", false},
		{"```text\nShall I proceed?\n```", false},
		{"~~~\n要不要上线\n~~~", false},
		{"Example: `Shall I proceed?`", false},
		{"The previous message said “Shall I proceed?”", false},
		{"引用：「要不要上线？」", false},
		{"    Shall I proceed?", false},
		{"难道你要不要上线还不清楚吗？", false},
		{"Wouldn't it be odd to ask shall I proceed?", false},
		{"The update is deployed.", false},
		{"Why would you like me to publish this?", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := conversationReplyQuestion(tc.text); (got != "") != tc.want {
				t.Fatalf("question=%q, want present=%v", got, tc.want)
			}
		})
	}
}

func conversationReplyRig(t *testing.T, extra ...proto.Item) (*Service, *fakeHub) {
	t.Helper()
	s, f := workService(t)
	c := stopped("lead", "Shall I publish the update?")
	c.Assistant, c.UpdatedAt = true, time.Now().UTC()
	f.sessions["box"] = []proto.Session{c}
	f.answerNode(DeviceSessionItems, func(string, json.RawMessage) (any, error) {
		items := []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Check the update."}}
		items = append(items, extra...)
		items = append(items, proto.Item{Role: "assistant", Kind: proto.KindText, Text: c.LastText})
		return map[string]any{"items": items}, nil
	})
	return s, f
}

func TestConversationReplyFallbackLifecycle(t *testing.T) {
	s, _ := conversationReplyRig(t)
	ctx := context.Background()
	s.conversationReplySettled(ctx, "box", "lead")
	cards := s.workCards()
	if len(cards) != 1 || cards[0].Summary == "" || len(cards[0].Questions) != 1 || len(cards[0].Questions[0].Options) != 0 {
		t.Fatalf("fallback missing or invented choices: %+v", cards)
	}
	if !cards[0].Private || s.internalCard(cards[0]) {
		t.Fatal("inferred ask can be delegated")
	}
	s.conversationReplySettled(ctx, "box", "lead")
	if len(s.workCards()) != 1 {
		t.Fatal("duplicate fallback")
	}
	if s.conversationReplyReminder("box", "lead", "en") == "" {
		t.Fatal("assistant was not reminded")
	}
	s.UserSpoke(ctx, SessionRef{MachineID: "box", SessionID: "lead"})
	if len(s.workCards()) != 0 {
		t.Fatal("user reply did not withdraw fallback")
	}
	if got := s.conversationReplyReminder("box", "lead", "en"); got != "" {
		t.Fatalf("answered fallback still prompts for a card: %s", got)
	}
	s.conversationReplySettled(ctx, "box", "lead")
	if len(s.workCards()) != 0 {
		t.Fatal("old transcript resurrected a replied question")
	}
}

func TestConversationReplyStructuredCardSuppressesFallback(t *testing.T) {
	for _, name := range []string{"ask_user", "task_review"} {
		for _, failed := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " rejected", false: " accepted"}[failed], func(t *testing.T) {
				s, _ := conversationReplyRig(t,
					proto.Item{Kind: "tool_use", ToolName: name, ToolUseID: "call", ToolInput: json.RawMessage(`{"verdict":"needs_user"}`)},
					proto.Item{Kind: "tool_result", ToolUseID: "call", IsError: failed})
				s.conversationReplySettled(context.Background(), "box", "lead")
				if got := len(s.workCards()); (got == 1) != failed {
					t.Fatalf("cards=%d failed=%v", got, failed)
				}
			})
		}
	}
}

func TestConversationReplyReplacementAndRestart(t *testing.T) {
	s, f := conversationReplyRig(t)
	ctx := context.Background()
	s.conversationReplySettled(ctx, "box", "lead")
	e := entryOf(t, s, "lead")
	// Restoring the durable work entry uses the same card ID and owner boundary.
	ix, keep := s.cardBack(s.newWorkView(ctx), e, time.Now())
	if !keep || ix == nil || ix.ID != e.InteractionID || !ix.Private {
		t.Fatalf("restored=%+v keep=%v", ix, keep)
	}
	_, err := s.toolAskUser(ctx, "box", "lead", json.RawMessage(`{"questions":[{"question":"Publish the update?"}],"why_owner":"irreversible","wait":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.workCards()) != 0 {
		t.Fatal("replacement ask_user did not remove fallback")
	}
	if got := s.conversationReplyReminder("box", "lead", "en"); got != "" {
		t.Fatalf("replaced fallback still prompts for a card: %s", got)
	}
	if len(s.pendingQuestions()) != 1 {
		t.Fatal("replacement card missing")
	}
	_ = f
}

func TestGoldenConversationReplyReminder(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		golden(t, "conversation_reply."+lang, prompts.RenderConversationReplyReminder(lang))
	}
}

func TestConversationReplyTurnEnded(t *testing.T) {
	s, _ := conversationReplyRig(t)
	s.TurnEnded(context.Background(), SessionRef{MachineID: "box", SessionID: "lead"})
	waitFor(t, "prose-only question after turn ended", func() bool { return len(s.workCards()) == 1 })
}

func TestConversationReplyBackgroundTurnDoesNotAnswer(t *testing.T) {
	s, f := conversationReplyRig(t)
	ctx := context.Background()
	s.conversationReplySettled(ctx, "box", "lead")
	s.workStarted(ctx, "box", "lead", time.Now())
	if len(s.workCards()) != 1 {
		t.Fatal("background turn withdrew unanswered question")
	}
	f.mu.Lock()
	f.sessions["box"][0].UpdatedAt = time.Now().Add(time.Minute)
	f.mu.Unlock()
	s.cardTick(ctx, s.newWorkView(ctx), [2]string{"box", "lead"}, time.Now())
	if len(s.workCards()) != 1 {
		t.Fatal("background completion withdrew unanswered question")
	}
}

func TestConversationReplyPersistsAndDelivers(t *testing.T) {
	_, f := conversationReplyRig(t)
	st := &workMemStore{}
	s := newServiceOn(t, f, st)
	ctx := context.Background()
	if err := st.PutSetting(ctx, settingsKey, map[string]any{"main": "main", "machine_id": "server", "main_machine_id": "server"}); err != nil {
		t.Fatal(err)
	}
	s.conversationReplySettled(ctx, "box", "lead")
	cards := s.workCards()
	if len(cards) != 1 {
		t.Fatalf("cards=%+v", cards)
	}
	id := cards[0].ID
	restarted := newServiceOn(t, f, st)
	snap := restarted.snapshot(ctx)
	found := false
	for _, ix := range snap.Interactions {
		if ix.ID == id {
			found = true
			if !ix.Private {
				t.Fatal("lost owner boundary after restart")
			}
			if ix.FoldedUnder != "main" || ix.FoldedUnderMachineID != "server" || ix.SessionID != "lead" || ix.MachineID != "box" {
				t.Fatalf("request home or answer target lost: %+v", ix)
			}
		}
	}
	if !found {
		t.Fatal("fallback not restored into the App snapshot")
	}
	answerCard(t, restarted, id, proto.Resolution{Answers: map[string]string{cards[0].Questions[0].Question: "Please keep it local."}})
	if len(restarted.workCards()) != 0 {
		t.Fatal("answered fallback still pending")
	}
	if got := f.sentToAgents(); len(got) != 1 {
		t.Fatalf("answer delivered %d times: %v", len(got), got)
	}
}

func TestConversationReplyLateReadCannotResurrect(t *testing.T) {
	s, f := conversationReplyRig(t)
	f.answerNode(DeviceSessionItems, func(string, json.RawMessage) (any, error) {
		s.clearConversationReply(context.Background(), "box", "lead")
		return map[string]any{"items": []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "Shall I proceed?"}}}, nil
	})
	s.conversationReplySettled(context.Background(), "box", "lead")
	if len(s.workCards()) != 0 {
		t.Fatal("late transcript read resurrected a replied ask")
	}
}

// Identical words delivered by another conversation are not the owner's reply.
// Exercise the real relay transport and turn-start hook before the native spoke.
func TestConversationReplyRelayPreservesButNativeUserClears(t *testing.T) {
	s, f := conversationReplyRig(t)
	ctx := context.Background()
	ref := SessionRef{MachineID: "box", SessionID: "lead"}
	s.conversationReplySettled(ctx, ref.MachineID, ref.SessionID)
	cards := s.workCards()
	if len(cards) != 1 {
		t.Fatalf("setup cards = %+v", cards)
	}
	id := cards[0].ID
	var source proto.MessageSource
	var tiedToUser bool
	f.mu.Lock()
	f.known[ref.SessionID] = true
	f.onAssistantSend = func(_ *fakeHub, params map[string]any) {
		raw, err := json.Marshal(params["message_source"])
		if err == nil {
			_ = json.Unmarshal(raw, &source)
		}
		_, tiedToUser = params["client_msg_id"]
	}
	f.mu.Unlock()
	_, _, err := s.sendRelay(ctx, ref.MachineID, ref.SessionID, relayMsg{
		From: "other-conversation", FromTitle: "Planning", Tool: "conversation_send", Text: "No", At: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if source.Kind != proto.SourceConversation || source.ConversationID != "other-conversation" || tiedToUser {
		t.Fatalf("relay lost its non-user provenance: source=%+v tiedToUser=%v", source, tiedToUser)
	}
	s.TurnStarted(ctx, ref)
	if got := s.workCards(); len(got) != 1 || got[0].ID != id {
		t.Fatalf("relayed No withdrew or replaced the fallback: %+v", got)
	}
	// UserSpoke is the hub event for native app/browser input, never relay delivery.
	s.UserSpoke(ctx, ref)
	if got := s.workCards(); len(got) != 0 {
		t.Fatalf("native user input did not withdraw the fallback: %+v", got)
	}
	if e := entryOf(t, s, ref.SessionID); e.InteractionID != "" || !e.Work.Deferred {
		t.Fatalf("native withdrawal was not recorded: %+v", e)
	}
}

func TestConversationReplyReminderRequiresActiveFallbackAfterRestart(t *testing.T) {
	for _, withdrawn := range []string{"answered", "missing interaction", "deferred"} {
		t.Run(withdrawn, func(t *testing.T) {
			_, f := conversationReplyRig(t)
			st := &workMemStore{}
			s := newServiceOn(t, f, st)
			ctx := context.Background()
			s.conversationReplySettled(ctx, "box", "lead")
			if s.conversationReplyReminder("box", "lead", "en") == "" {
				t.Fatal("active fallback has no reminder")
			}
			switch withdrawn {
			case "answered":
				s.UserSpoke(ctx, SessionRef{MachineID: "box", SessionID: "lead"})
			default:
				e := entryOf(t, s, "lead")
				if withdrawn == "missing interaction" {
					e.InteractionID = ""
				} else {
					e.Work.Deferred = true
				}
				s.putWork(ctx, e)
			}
			restarted := newServiceOn(t, f, st)
			if !restarted.loadWork(ctx) {
				t.Fatal("work did not reload")
			}
			if got := restarted.conversationReplyReminder("box", "lead", "en"); got != "" {
				t.Fatalf("withdrawn fallback reminder survived restart: %s", got)
			}
		})
	}
}
