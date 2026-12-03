package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestOutboundToneAdaptRouteRequiresFullUserDevice(t *testing.T) {
	h := newTestHub(t)
	store := newPairStore()
	h.store = store

	future := time.Now().Add(time.Hour)
	for _, entry := range []struct {
		dt    db.DeviceToken
		token string
	}{
		{db.DeviceToken{ID: "dev_full", Name: "Web", Kind: "web", Role: roleFull}, "jd_full_tone"},
		{db.DeviceToken{ID: "dev_watch", Name: "Watch", Kind: "watch", Role: roleAnswer}, "jd_answer_tone"},
		{db.DeviceToken{ID: "dev_ro", Name: "RO", Kind: tokenKindReadOnly, Role: roleReadOnly, ExpiresAt: &future}, "jd_ro_tone"},
		{db.DeviceToken{ID: "dev_scoped", Name: "Scoped", Kind: "other", Role: roleScoped, Scopes: []string{"agents.read"}}, "jd_scoped_tone"},
	} {
		if err := store.CreateDeviceToken(t.Context(), entry.dt, hashToken(entry.token)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreatePairToken(t.Context(), hashToken("jp_pair_tone"), future, ""); err != nil {
		t.Fatal(err)
	}

	mgr, _ := connectInboxManager(t, h)
	var forwarded atomic.Int32
	mgr.mu.Lock()
	mgr.http = func(_ context.Context, r assistantwire.HTTPRequest) (any, error) {
		forwarded.Add(1)
		body, _ := json.Marshal(assistantwire.OutboundToneAdaptResponse{Text: "I will follow up."})
		return assistantwire.HTTPResponse{
			Status: http.StatusOK,
			Header: map[string][]string{"Content-Type": {"application/json"}},
			Body:   body,
		}, nil
	}
	mgr.mu.Unlock()

	mux := h.routes()
	const path = "/api/v1/assistant/outbound/adapt-tone"
	const payload = `{"text":"Example Owner will follow up.","from_identity":"bot","to_identity":"user"}`

	for _, tc := range []struct {
		name  string
		token string
	}{
		{"master_token", h.cfg.Token},
		{"pairing_token", "jp_pair_tone"},
		{"answer_only_watch", "jd_answer_tone"},
		{"readonly_token", "jd_ro_tone"},
		{"scoped_token", "jd_scoped_tone"},
	} {
		t.Run("rejects_"+tc.name, func(t *testing.T) {
			code, _ := call(t, mux, http.MethodPost, path, tc.token, payload)
			if code != http.StatusForbidden {
				t.Fatalf("%s: status=%d, want 403", tc.name, code)
			}
		})
	}
	if forwarded.Load() != 0 {
		t.Fatalf("unauthorized callers reached manager %d times", forwarded.Load())
	}

	code, out := call(t, mux, http.MethodPost, path, "jd_full_tone", payload)
	if code != http.StatusOK || out["text"] != "I will follow up." {
		t.Fatalf("full registered device: status=%d out=%v", code, out)
	}
	if forwarded.Load() != 1 {
		t.Fatalf("full registered device forwarded %d times, want 1", forwarded.Load())
	}
}
