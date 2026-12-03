package assistant

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

const ownerChatDecisionPrefix = "owner-chat:"

type ownerChatDecisionContextKey struct{}

func ownerChatDecisionProof(ctx context.Context) db.TodoDecisionRow {
	proof, _ := ctx.Value(ownerChatDecisionContextKey{}).(db.TodoDecisionRow)
	return proof
}

// verifiedChatCancellation never treats a relayed reason as owner input. New
// decisions name a hub-verified quote; old relays must reread the actual source.
func (s *Service) verifiedChatCancellation(ctx context.Context, t Todo, d db.TodoDecisionRow) bool {
	if d.Source != db.DecisionManual || d.SourceMachine == "" || d.SourceSession == "" || strings.TrimSpace(d.Reason) == "" {
		return false
	}
	supervisor := t.Origin
	if t.Supervision != nil && t.Supervision.Supervisor != "" {
		supervisor = t.Supervision.Supervisor
	}
	if d.SourceSession != supervisor && !s.isMain(ctx, d.SourceSession) {
		return false
	}
	var quote *relayRequest
	if strings.HasPrefix(d.SourceMessage, ownerChatDecisionPrefix) {
		quote = s.verifiedQuote(ctx, d.SourceSession, strings.TrimPrefix(d.SourceMessage, ownerChatDecisionPrefix))
	} else if d.SourceMessage == "" {
		var err error
		quote, err = s.resolveQuote(ctx, d.SourceSession, d.Reason)
		if err != nil {
			return false
		}
	} else {
		return false
	}
	if quote == nil || quote.Conversation == "" || quote.MessageID == "" || quote.At.IsZero() ||
		quote.At.Truncate(time.Microsecond).After(d.CreatedAt.Truncate(time.Microsecond)) ||
		quote.At.Before(t.CreatedAt.Truncate(time.Microsecond)) ||
		t.ReopenedAt != nil && quote.At.Before(t.ReopenedAt.Truncate(time.Microsecond)) ||
		quoteExcerpt(quote.Text, oneLine(d.Reason)) == "" {
		return false
	}
	for _, received := range s.investigationReceivedFindings(t.ID) {
		if quote.At.Before(received.Finding.ReportedAt.Truncate(time.Microsecond)) {
			return false
		}
	}
	s.logf("task %s: verified owner cancellation decision %s from conversation %s message %s", t.ID, d.ID, quote.Conversation, quote.MessageID)
	return true
}
