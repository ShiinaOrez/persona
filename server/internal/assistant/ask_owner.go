package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Agents' cards stay with the owner (Settings.AgentCardsToOwner, #20354; docs/assistant/unified-entry.md "Agents'
// cards to the owner"). Off (the default): an ordinary Agent's question, permission, plan or terminal dialog goes to
// a supervising conversation first, its task's supervisor through askLadder or the main conversation as an internal
// reviewer through handNonOwnerCard. On: neither route takes it and the card is announced to the owner at once.
//
// Only ordinary Agents' cards are kept: an assistant conversation's own internal cards (the main, a lead, the
// background supervisor, a scheduled or hub-opened conversation: #18619, #18719), ask_user, confirm-outbound, extension
// and manager-tool approvals keep their routes, because their reviewer is part of their safety boundary.

// askOwnerLookup bounds ownerKeepsAgentCard's lookups, as the routes it precedes bound theirs.
var askOwnerLookup = 3 * time.Second

// agentCardsToOwner reports whether the switch is on.
func (s *Service) agentCardsToOwner(ctx context.Context) bool {
	v := s.settings(ctx).AgentCardsToOwner
	return v != nil && *v
}

// ownerKeepsAgentCard reports whether card ix skips every supervisor route because the switch is on and an ordinary
// Agent raised it.
func (s *Service) ownerKeepsAgentCard(ctx context.Context, ix proto.Interaction) bool {
	// Every caller announces a card: the lookups below never hold it past their own bound (SUPER_RULES 5).
	ctx, cancel := context.WithTimeout(ctx, askOwnerLookup)
	defer cancel()
	cfg := s.settings(ctx)
	if cfg.AgentCardsToOwner == nil || !*cfg.AgentCardsToOwner || ix.SessionID == "" || ix.ToolName == "ask_user" {
		return false
	}
	switch ix.Kind {
	case proto.IxQuestion, proto.IxPermission, proto.IxPlan, proto.IxScreen:
	default:
		return false
	}
	switch s.inputCardSource(ix, false) {
	case cardConfirmOutbound, cardExtensionApproval, cardToolPermission:
		return false
	}
	if cfg.supervisorConversation(ix.SessionID) {
		return false
	}
	// A scheduled or hub-opened assistant conversation is known from what the manager persisted, so it keeps its
	// reviewer while its node cannot be asked (#18619).
	if s.unattendedAssistantConversation(ctx, ix.MachineID, ix.SessionID) {
		return false
	}
	// Only a node's answer that the session is an ordinary Agent hands the card to the owner. A failed or missing
	// answer keeps the existing route: an assistant conversation's card must never lose its reviewer by default.
	var res struct {
		Session proto.Session `json:"session"`
		OK      bool          `json:"ok"`
	}
	if err := s.call(ctx, ix.MachineID, DeviceSessionGet, map[string]any{"session_id": ix.SessionID}, &res); err != nil || !res.OK {
		return false
	}
	return !res.Session.Assistant
}

// isNonOwnerAgentCardSource reports whether src is an ordinary Agent card source that would otherwise
// route to a supervisor and count as category 0 if pushed to the owner.
func isNonOwnerAgentCardSource(src string) bool {
	return src == cardAgentPermission || src == cardAgentQuestion || src == cardAgentPlan
}

// stampOwnerAgentCard records the producer-side cardAgentCardsToOwner source for a non-six-class card
// kept for the owner by Settings.AgentCardsToOwner, leaving genuine six-class and owner-turn sources intact.
func (s *Service) stampOwnerAgentCard(ix proto.Interaction) {
	if ix.ID == "" || ix.Private {
		return
	}
	if isNonOwnerAgentCardSource(s.inputCardSource(ix, false)) {
		s.cardAsks.Store(ix.ID, cardAgentCardsToOwner)
	}
}

// releaseOwnerAgentCards hands the owner the Agents' cards a supervisor still holds once the switch is on, as when
// their hold runs out (ringAsks): turning the switch on must not leave a card waiting on a conversation for minutes.
func (s *Service) releaseOwnerAgentCards(ctx context.Context) {
	if !s.agentCardsToOwner(ctx) {
		return
	}
	var held []proto.Interaction
	todos := map[string]string{}
	s.fleet.mu.Lock()
	for id, p := range s.fleet.interactions {
		if p.route != nil && !p.claimed && !p.told && !p.ix.Private { // a private card keeps its App-only boundary
			held = append(held, p.ix)
			todos[id] = p.route.todo
		}
	}
	s.fleet.mu.Unlock()
	byTodo := map[string][]string{}
	for _, ix := range held {
		if s.ownerKeepsAgentCard(ctx, ix) {
			s.stampOwnerAgentCard(ix)
			byTodo[todos[ix.ID]] = append(byTodo[todos[ix.ID]], ix.ID)
		}
	}
	for todo, ids := range byTodo {
		s.logf("asks %v: agent cards go to the owner, released from their supervisor", ids)
		s.ringAsks(todo, ids, nil, escalation{})
	}
}
