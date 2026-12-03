package node

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestClearSegmentInterrupt(t *testing.T) {
	for _, tc := range []struct{ name, code string }{
		{"expired", "segment_confirmation_expired"},
		{"changed", "segment_turn_changed"},
		{"manager question", "segment_interaction_pending"},
		{"local permission", "segment_interaction_pending"},
		{"native approval", "segment_interaction_pending"},
		{"background work", "segment_background_work"},
		{"unverified background", "segment_background_work"},
		{"concurrent send", assistantwire.CodeConversationBusy},
		{"confirmed turn", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, c, f := clearSegmentCodex(t)
			data, err := nodeCall(t, n, "assistant.segment.turn", map[string]any{"session_id": testThread})
			var turn struct {
				Status    string    `json:"status"`
				TurnID    string    `json:"turn_id"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err != nil || json.Unmarshal(data, &turn) != nil || turn.Status != proto.StatusWorking || turn.TurnID != "turn-1" || !turn.ExpiresAt.After(time.Now()) {
				t.Fatalf("read current turn: %s, %v", data, err)
			}
			req := map[string]any{"session_id": testThread, "expected_turn_id": turn.TurnID, "expires_at": turn.ExpiresAt}
			switch tc.name {
			case "expired":
				req["expires_at"] = time.Now().Add(-time.Second)
			case "changed":
				codexEvent(t, c, "turn/started", map[string]any{"threadId": testThread, "turn": map[string]string{"id": "turn-2"}})
			case "manager question":
				n.setPendingInteractionSessions([]string{testThread})
			case "local permission":
				_, leave := n.activeAsks.enter(proto.Interaction{SessionID: testThread, Kind: proto.IxPermission})
				defer leave()
			case "native approval":
				c.mu.Lock()
				c.asks["1"] = func() {}
				c.mu.Unlock()
			case "background work":
				f.mu.Lock()
				f.results["thread/backgroundTerminals/list"] = map[string]any{"data": []map[string]string{{"command": "watch a build"}}}
				f.mu.Unlock()
			case "unverified background":
				f.mu.Lock()
				delete(f.results, "thread/backgroundTerminals/list")
				f.mu.Unlock()
			case "concurrent send":
				defer n.typing.lock(testThread)()
			}
			if tc.code == "" {
				go func() {
					tick := time.NewTicker(time.Millisecond)
					defer tick.Stop()
					for {
						select {
						case <-t.Context().Done():
							return
						case <-tick.C:
							if len(f.sent("turn/interrupt")) != 0 {
								_ = f.push(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": testThread, "turn": map[string]string{"id": "turn-1", "status": "interrupted"}}})
								return
							}
						}
					}
				}()
				data, err = nodeCall(t, n, "assistant.segment.interrupt", req)
				var result struct{ Settled bool }
				if err != nil || json.Unmarshal(data, &result) != nil || !result.Settled {
					t.Fatalf("interrupt: %s, %v", data, err)
				}
				calls := f.sent("turn/interrupt")
				if len(calls) != 1 || string(calls[0].Params) != `{"threadId":"`+testThread+`","turnId":"turn-1"}` {
					t.Fatalf("interrupt calls: %v", calls)
				}
				if _, err := nodeCall(t, n, "assistant.segment.retire", map[string]any{"session_id": testThread}); err != nil {
					t.Fatalf("retire after interrupt: %v", err)
				}
			} else {
				_, err = nodeCall(t, n, "assistant.segment.interrupt", req)
				var failure *rpc.Error
				var current struct {
					Status, Delivered string
					TurnID            string `json:"turn_id"`
				}
				if !errors.As(err, &failure) || failure.Code != tc.code || json.Unmarshal(failure.Data, &current) != nil || current.Status == "" || current.Delivered != "none" {
					t.Fatalf("want %s with current state, got %v %+v", tc.code, err, failure)
				}
				if len(f.sent("turn/interrupt")) != 0 || current.TurnID != c.turn() {
					t.Fatal("a refusal interrupted a turn or returned stale state")
				}
			}
			if len(f.sent("thread/backgroundTerminals/clean")) != 0 {
				t.Fatal("clear called the broad Stop cleanup")
			}
			if st, _ := n.state.get(testThread); st.StopCause != "" {
				t.Fatalf("clear recorded a user Stop: %v", st.StopCause)
			}
		})
	}
}

func clearSegmentCodex(t *testing.T) (*Node, *codexConn, *fakeAppServer) {
	t.Helper()
	n := codexTestNode(t)
	withFakeHub(t, n)
	p, c, f := newFakeCodex(t, n, t.TempDir())
	p.id, c.threadID = testThread, testThread
	n.procs[testThread] = p
	n.state.put(testThread, sessionState{Launcher: "codex", Cwd: p.cwd})
	f.mu.Lock()
	f.results["thread/backgroundTerminals/list"] = map[string]any{"data": []any{}}
	f.results["thread/read"] = map[string]any{"thread": map[string]any{"id": testThread, "status": map[string]string{"type": "active"}}}
	f.mu.Unlock()
	codexEvent(t, c, "turn/started", map[string]any{"threadId": testThread, "turn": map[string]any{"id": "turn-1"}})
	return n, c, f
}

func TestClearSegmentWithoutOwnedTurnRefuses(t *testing.T) {
	n := codexTestNode(t)
	n.state.put(testThread, sessionState{Launcher: "claude"})
	_, err := nodeCall(t, n, "assistant.segment.interrupt", map[string]any{"session_id": testThread, "expected_turn_id": "unproven", "expires_at": time.Now().Add(time.Second)})
	if got := rpcCode(err); got != "segment_turn_unverified" {
		t.Fatalf("unverified turn: %v", err)
	}
}

func TestClearSegmentRetireRefusesQueuedInputAndPendingCard(t *testing.T) {
	for _, kind := range []string{"queued input", "pending card"} {
		t.Run(kind, func(t *testing.T) {
			n, c, _ := clearSegmentCodex(t)
			codexEvent(t, c, "turn/completed", map[string]any{"threadId": testThread, "turn": map[string]string{"id": "turn-1", "status": "completed"}})
			switch kind {
			case "queued input":
				c.p.mu.Lock()
				c.p.written = append(c.p.written, assistantInput{queued: true})
				c.p.mu.Unlock()
			case "pending card":
				n.setPendingInteractionSessions([]string{testThread})
			}
			call := func() error {
				_, err := nodeCall(t, n, "assistant.segment.retire", map[string]any{"session_id": testThread, "segment_epoch": 1})
				return err
			}
			if err := call(); rpcCode(err) != assistantwire.CodeConversationBusy {
				t.Fatalf("retired with %s: %v", kind, err)
			}
			if st, _ := n.state.get(testThread); st.SegmentRetired {
				t.Fatal("refusal retired the segment")
			}
			n.setPendingInteractionSessions(nil)
			c.p.mu.Lock()
			c.p.written = nil
			c.p.mu.Unlock()
			if err := call(); err != nil {
				t.Fatalf("retirement retry: %v", err)
			}
		})
	}
}

func TestClearSegmentRechecksTurnAndApprovalAfterInventory(t *testing.T) {
	for _, kind := range []string{"new turn", "new approval"} {
		t.Run(kind, func(t *testing.T) {
			n, c, f := clearSegmentCodex(t)
			want := "segment_turn_changed"
			if kind == "new approval" {
				want = "segment_interaction_pending"
			}
			c.writeMessage = func(raw []byte) error {
				var call codexMessage
				if json.Unmarshal(raw, &call) == nil && call.Method == "thread/read" {
					if kind == "new turn" {
						codexEvent(t, c, "turn/started", map[string]any{"threadId": testThread, "turn": map[string]string{"id": "turn-2"}})
					} else {
						n.setPendingInteractionSessions([]string{testThread})
					}
				}
				return c.p.write(raw)
			}
			_, err := nodeCall(t, n, "assistant.segment.interrupt", map[string]any{
				"session_id": testThread, "expected_turn_id": "turn-1", "expires_at": time.Now().Add(time.Minute),
			})
			if rpcCode(err) != want || len(f.sent("turn/interrupt")) != 0 {
				t.Fatalf("changed during validation: %v, interrupt calls %v", err, f.sent("turn/interrupt"))
			}
		})
	}
}

func TestClearSegmentRetireRechecksCardAfterRefreshingTasks(t *testing.T) {
	n, c, _ := clearSegmentCodex(t)
	codexEvent(t, c, "turn/completed", map[string]any{"threadId": testThread, "turn": map[string]string{"id": "turn-1", "status": "completed"}})
	// Wait for the completion notification's inventory sync before making the cached list stale.
	waitFor(t, "completion inventory", func() bool {
		c.p.mu.Lock()
		defer c.p.mu.Unlock()
		return c.p.tasksObserved
	})
	c.p.mu.Lock()
	c.p.tasks = []string{"finished background task"}
	c.p.mu.Unlock()
	c.writeMessage = func(raw []byte) error {
		var call codexMessage
		if json.Unmarshal(raw, &call) == nil && call.Method == "thread/backgroundTerminals/list" {
			n.setPendingInteractionSessions([]string{testThread})
		}
		return c.p.write(raw)
	}
	req := map[string]any{"session_id": testThread, "segment_epoch": 1}
	if _, err := nodeCall(t, n, "assistant.segment.retire", req); rpcCode(err) != assistantwire.CodeConversationBusy {
		t.Fatalf("retirement after card arrived: %v", err)
	}
	if st, _ := n.state.get(testThread); st.SegmentRetired {
		t.Fatal("retirement sealed while a card was pending")
	}
	n.setPendingInteractionSessions(nil)
	if _, err := nodeCall(t, n, "assistant.segment.retire", req); err != nil {
		t.Fatalf("retirement retry: %v", err)
	}
}
