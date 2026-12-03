package assistant

import (
	"cmp"
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/inboxoffer/inboxofferadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// What an Inbox item offers the user now, decided here once for every client (#19151, docs/assistant/inbox.md "Item
// actions"; the rules are internal/assistant/inboxoffer's): can_reply and can_draft on every listed item, actions on its
// suggestion, and on the item's own page the hand-off presets and targets. The list's kept bytes depend on the item
// alone (inbox_list_memo.go), so the item's offers read only the item: the live reply policy, the visibility settings
// and the hub's module flags are still applied when the user acts (POST …/draft re-checks the policy; a client hides a
// mail's reply while the hub's mail module is off, as for every mail surface).

// itemOffers are what listed() writes as the item's can_reply and can_draft.
func itemOffers(it *InboxItem) assistantwire.InboxItemOffers {
	var r inboxofferadapt.Reply
	// The order the reply route tries (replyInboxDoFull): a connector's thread, the extension that took Lark over, mail.
	switch {
	case it.Connector != nil:
		r.Connector(it.Connector.CanReply)
	case migratedThread(it) != "":
		r.Thread()
	case it.Mail != nil:
		r.Mail()
	}
	if it.DoneAt != nil {
		r.Done()
	}
	if g := currentSuggestion(it); g != nil {
		r.Suggestion(g.Kind, g.Handback)
	}
	if it.VisibilityExcluded {
		r.Quarantined()
	}
	if route := listedReplyRoute(it); route != "" {
		r.Policy(route)
	}
	return r.Offers()
}

// listedReplyRoute is the reply policy's route for exactly what the item holds now: the compiled snapshot's, else the
// legacy classification's, and "" when neither was made for its current content (new messages since, or never
// classified: the draft route classifies it then).
func listedReplyRoute(it *InboxItem) string {
	if snap := it.ReplyPolicy; snap != nil && snap.Route != "" {
		if snap.ContentVersion == replyPolicyContentVersion(it) {
			return snap.Route
		}
		return ""
	}
	if it.ReplyMode != "" && it.ReplyClassifiedOf == replyPolicyContentVersion(it) {
		return it.ReplyMode
	}
	return ""
}

// suggestionOffers are what listed() writes as the suggestion's actions.
func suggestionOffers(g *InboxSuggestion) assistantwire.InboxSuggestionOffers {
	if g.TargetStale {
		return assistantwire.InboxSuggestionOffers{Actions: []assistantwire.InboxSuggestionAction{assistantwire.InboxSuggestionActionReject}}
	}
	return inboxofferadapt.Suggestion(g.Kind, g.Handback)
}

// inboxHandoffOffers are GET /api/v1/inbox/{id}'s handoff for the user's own devices, using only this manager's devices
// and settings. The live Agent and Persona conversation lists are ranked independently.
func (s *Service) inboxHandoffOffers(ctx context.Context, item *InboxItem, lang i18n.Lang, allConversations bool) *assistantwire.InboxHandoffOffers {
	var h inboxofferadapt.Handoff
	if s.devs != nil {
		cfg := s.settings(ctx)
		archived, archiveKnown := s.archivedSet()
		for _, d := range s.devs.List() {
			if !d.Online {
				continue
			}
			background := s.backgroundMatcher(ctx, d.ID)
			sessions := s.deletionRows(ctx, d.ID, s.decorated(d.ID), false)
			sessions = slices.DeleteFunc(sessions, func(row proto.Session) bool {
				if !row.Assistant {
					return false
				}
				_, isArchived := archived[row.SessionID]
				processing := item.Agent != nil && item.Agent.SessionID == row.SessionID && s.sameMachine(item.Agent.MachineID, d.ID)
				return !d.Reachable || !archiveKnown || isArchived || processing ||
					row.SessionID == cfg.Main || row.SessionID == cfg.BackgroundSupervisor || background.matches(&row) ||
					spaceOf(row) != "" || s.isGuest(ctx, d.ID, row.SessionID) || s.isInboxModelCall(ctx, d.ID, row.SessionID, row.Origin)
			})
			h.Computer(cmp.Or(d.Name, d.ID), d.Online, sessions)
		}
	}
	out := h.Offers(string(lang), allConversations)
	return &out
}
