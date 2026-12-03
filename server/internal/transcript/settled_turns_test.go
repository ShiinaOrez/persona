package transcript

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSettledTurnMaskAndActiveTurnStartSeq(t *testing.T) {
	t.Run("subsequent user input settles prior turns only", func(t *testing.T) {
		items := []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "reply 1"},
			{ID: "u2#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "turn 2"},
			{ID: "a2#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "streaming 2"},
		}
		got := SettledTurnMask(items)
		want := []bool{true, true, false, false}
		if !slices.Equal(got, want) {
			t.Fatalf("mask = %v, want %v", got, want)
		}
		beforeSeq, throughSeq, ok := ActiveTurnStartSeq(items)
		if !ok || beforeSeq != 3 || throughSeq != 0 {
			t.Fatalf("ActiveTurnStartSeq = (%d, %d, %v), want (3, 0, true)", beforeSeq, throughSeq, ok)
		}
	})

	t.Run("wake input settles prior turn while mid-turn queued and tool results do not", func(t *testing.T) {
		items := []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "reply 1"},
			{ID: "w2#0", Seq: 3, Role: "user", Kind: proto.KindText, Wake: true, Text: "bg wake"},
			{ID: "a2#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "working"},
			{ID: "u2q#0", Seq: 5, Role: "user", Kind: proto.KindText, Queued: true, Text: "mid-turn steer"},
			{ID: "tr#0", Seq: 6, Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: "ok"},
			{ID: "ti#0", Seq: 7, Role: "user", Kind: proto.KindImage, ToolUseID: "t1"},
			{ID: "bg#0", Seq: 8, Role: "user", Kind: proto.KindText, Task: &proto.TaskNote{TaskID: "bg1"}, Text: "mid-turn note"},
			{ID: "a2b#0", Seq: 9, Role: "assistant", Kind: proto.KindText, Text: "still working"},
		}
		got := SettledTurnMask(items)
		want := []bool{true, true, false, false, false, false, false, false, false}
		if !slices.Equal(got, want) {
			t.Fatalf("mask = %v, want %v", got, want)
		}
		beforeSeq, throughSeq, ok := ActiveTurnStartSeq(items)
		if !ok || beforeSeq != 3 || throughSeq != 0 {
			t.Fatalf("ActiveTurnStartSeq = (%d, %d, %v), want (3, 0, true)", beforeSeq, throughSeq, ok)
		}
	})

	t.Run("matching turn_duration settles same-seq agy reply and ignores late duration for earlier turn", func(t *testing.T) {
		closedSameSeq := []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "reply 1"},
			{ID: "a1#turn_duration", Seq: 2, Role: "system", Kind: "turn_duration", TurnDuration: &proto.TurnDuration{UserItemID: "u1#0"}},
		}
		if got := SettledTurnMask(closedSameSeq); !slices.Equal(got, []bool{true, true, false}) {
			t.Fatalf("same-seq turn_duration mask = %v, want [true true false]", got)
		}
		beforeSeq, throughSeq, ok := ActiveTurnStartSeq(closedSameSeq)
		if !ok || beforeSeq != 0 || throughSeq != 2 {
			t.Fatalf("ActiveTurnStartSeq(closedSameSeq) = (%d, %d, %v), want (0, 2, true)", beforeSeq, throughSeq, ok)
		}

		lateDuration := []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "reply 1"},
			{ID: "u2#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "turn 2"},
			{ID: "a2#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "streaming 2"},
			{ID: "d1#0", Seq: 5, Role: "system", Kind: "turn_duration", TurnDuration: &proto.TurnDuration{UserItemID: "u1#0"}},
		}
		if got := SettledTurnMask(lateDuration); !slices.Equal(got, []bool{true, true, false, false, false}) {
			t.Fatalf("late turn_duration mask = %v, want [true true false false false]", got)
		}
		beforeSeq, throughSeq, ok = ActiveTurnStartSeq(lateDuration)
		if !ok || beforeSeq != 3 || throughSeq != 0 {
			t.Fatalf("ActiveTurnStartSeq(lateDuration) = (%d, %d, %v), want (3, 0, true)", beforeSeq, throughSeq, ok)
		}
	})

	t.Run("retired segments always settle and unsequenced user items do not close higher seq cards", func(t *testing.T) {
		retired := []proto.Item{
			{ID: "a0#0", Seq: 5, Role: "assistant", Kind: proto.KindText, Text: "old", RetiredSegment: true},
		}
		if got := SettledTurnMask(retired); !slices.Equal(got, []bool{true}) {
			t.Fatalf("retired mask = %v, want [true]", got)
		}

		unsequencedUser := []proto.Item{
			{ID: "a1#0", Seq: 7, Role: "assistant", Kind: proto.KindText, Text: "card"},
			{ID: "user-text", Seq: 0, Role: "user", Kind: proto.KindText, Text: "user"},
		}
		if got := SettledTurnMask(unsequencedUser); !slices.Equal(got, []bool{false, false}) {
			t.Fatalf("unsequenced user mask = %v, want [false false]", got)
		}

		if beforeSeq, throughSeq, ok := ActiveTurnStartSeq([]proto.Item{{ID: "a1#0", Seq: 7, Role: "assistant", Kind: proto.KindText}}); ok || beforeSeq != 0 || throughSeq != 0 {
			t.Fatalf("assistant-only live tail should fail closed, got (%d, %d, %v)", beforeSeq, throughSeq, ok)
		}
	})
}
