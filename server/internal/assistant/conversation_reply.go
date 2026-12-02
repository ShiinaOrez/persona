package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

const conversationReplyBy = "conversation_reply"

// conversationReplyQuestion deliberately recognizes direct offers only. It is a
// visibility safety net, never an authorization or a guessed set of choices.
func conversationReplyQuestion(reply string) string {
	var fence string
	for _, raw := range strings.Split(reply, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			marker := line[:3]
			if fence == "" {
				fence = marker
			} else if marker == fence {
				fence = ""
			}
			continue
		}
		if fence != "" || strings.HasPrefix(line, ">") || strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "\t") {
			continue
		}
		// Inline examples and quoted statements are evidence, not the assistant asking.
		line = conversationReplyUnquoted(line)
		lower := strings.ToLower(line)
		rhetorical := false
		for _, word := range []string{"难道", "岂", "反问", "不是吗", "isn't", "wouldn't", "why would", "surely"} { // i18n-ignore: matching source prose
			rhetorical = rhetorical || strings.Contains(lower, word)
		}
		if rhetorical {
			continue
		}
		for _, word := range []string{"要不要", "是否需要我", "你是否同意", "请你确认", "would you like me to ", "do you want me to ", "shall i ", "should i ", "please confirm whether ", "can you confirm whether ", "してもよいですか", "ましょうか"} { // i18n-ignore: matching source prose
			if strings.Contains(lower, word) {
				return clip(strings.TrimSpace(raw), 600)
			}
		}
	}
	return ""
}

// decisionCardInTurn checks successful tool results, not tool names mentioned in
// prose. A rejected tool call cannot make an otherwise invisible question safe.
func decisionCardInTurn(items []proto.Item) bool {
	calls := map[string]bool{}
	for _, it := range items {
		if it.ToolName != "" && it.ToolUseID != "" {
			name := it.ToolName
			if name == "ask_user" || strings.HasSuffix(name, "__ask_user") {
				calls[it.ToolUseID] = true
			}
			if name == "task_review" || strings.HasSuffix(name, "__task_review") {
				var a struct {
					Verdict string `json:"verdict"`
				}
				if json.Unmarshal(it.ToolInput, &a) == nil && a.Verdict == reviewNeedsUser {
					calls[it.ToolUseID] = true
				}
			}
		}
		if it.Kind == "tool_result" && !it.IsError && calls[it.ToolUseID] {
			return true
		}
	}
	return false
}

// conversationReplySettled uses the completed transcript, then rechecks the turn
// under the work generation lock so a late read cannot resurrect a replied ask.
func (s *Service) conversationReplySettled(ctx context.Context, machine, sid string) {
	c, ok := s.session(ctx, machine, sid)
	if !ok || !c.Assistant || c.Archived || c.Starting || c.TurnError != "" ||
		c.Status != proto.StatusDone && c.Status != proto.StatusIdle || !s.loadWork(ctx) {
		return
	}
	k := [2]string{machine, sid}
	s.work.mu.Lock()
	s.work.init()
	generation := s.work.generation[k]
	old := s.work.entries[k]
	done := old != nil && sameTurn(c, old.TurnAt) && old.Work.By == conversationReplyBy
	s.work.mu.Unlock()
	if done {
		return
	}
	_, reply, items, err := s.lastTurnRead(ctx, machine, sid)
	if err != nil || reply == "" || decisionCardInTurn(items) {
		return
	}
	question := conversationReplyQuestion(reply)
	if question == "" {
		return
	}
	now, ok := s.session(ctx, machine, sid)
	if !ok || now.Starting || now.Status != proto.StatusDone && now.Status != proto.StatusIdle || !sameTurn(now, c.UpdatedAt) || now.PendingInteractions > 0 || len(now.Queued) > 0 {
		return
	}
	w := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, By: conversationReplyBy,
		TurnAt: c.UpdatedAt, At: time.Now().UTC(), Line: workT(s.lang(ctx), "conversation_reply"),
		Questions: []proto.Question{{Question: workT(s.lang(ctx), "conversation_reply_question", i18n.Args{"question": question})}}}
	ix := workCard(machine, c, w, workCardPrefix+randomHex(6))
	w.InteractionID = ix.ID
	e := db.SessionWork{MachineID: machine, SessionID: sid, TurnAt: c.UpdatedAt, Work: w, InteractionID: ix.ID, UpdatedAt: w.At}
	s.work.mu.Lock()
	if s.work.generation[k] != generation {
		s.work.mu.Unlock()
		return
	}
	if current := s.work.entries[k]; current != nil && (current.InteractionID != "" || current.TurnAt.After(e.TurnAt) || current.Work.By == conversationReplyBy && sameTurn(c, current.TurnAt)) {
		s.work.mu.Unlock()
		return
	}
	s.work.entries[k], s.work.cards[ix.ID] = &e, ix
	s.work.mu.Unlock()
	s.saveWork(e)
	s.publishSoon()
}

// clearConversationReply is only a withdrawal of the inferred fallback. It never
// records an answer or authorizes the operation described in the conversation.
func (s *Service) clearConversationReply(ctx context.Context, machine, sid string) {
	if !s.loadWork(ctx) {
		return
	}
	var changed []db.SessionWork
	s.work.mu.Lock()
	s.work.init()
	if machine != "" {
		s.work.generation[[2]string{machine, sid}]++
	}
	for k, current := range s.work.entries {
		if k[1] != sid || machine != "" && k[0] != machine {
			continue
		}
		s.work.generation[k]++ // invalidate a transcript read already in flight
		if current.Work.By != conversationReplyBy || current.InteractionID == "" {
			continue
		}
		delete(s.work.cards, current.InteractionID)
		current.InteractionID, current.Work.InteractionID = "", ""
		current.Work.Deferred = true
		current.UpdatedAt = time.Now().UTC()
		changed = append(changed, *current)
	}
	s.work.mu.Unlock()
	for _, e := range changed {
		s.saveWork(e)
	}
	if len(changed) > 0 {
		s.publishSoon()
	}
}

// conversationReplyUnquoted drops examples while retaining an offer outside the
// quotation, including a suggested one-word reply quoted within that offer.
func conversationReplyUnquoted(line string) string {
	var out strings.Builder
	var close rune
	for _, ch := range line {
		if close != 0 {
			if ch == close {
				close = 0
			}
			continue
		}
		switch ch {
		case '`', '"':
			close = ch
		case '“':
			close = '”'
		case '「':
			close = '」'
		case '『':
			close = '』'
		default:
			out.WriteRune(ch)
		}
	}
	return out.String()
}

func (s *Service) conversationReplyReminder(machine, sid, language string) string {
	e, ok := s.workEntry([2]string{machine, sid})
	if !ok || e.Work.By != conversationReplyBy || e.InteractionID == "" || e.Work.Deferred {
		return ""
	}
	return prompts.RenderConversationReplyReminder(language)
}
