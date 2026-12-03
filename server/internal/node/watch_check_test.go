package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestWatchCheckHashesBeyondSummary(t *testing.T) {
	prefix := strings.Repeat("x", proto.WatchCheckSummaryBytes)
	var previous string
	for _, suffix := range []string{"a", "b"} {
		raw, _ := json.Marshal(proto.RoutineCheckParams{Command: "printf '%s' " + shellQuote(prefix+suffix), Timeout: 30})
		got, err := executeRoutineCheck(t.Context(), raw, true)
		sum := sha256.Sum256([]byte(prefix + suffix))
		if err != nil || got.OutputHash != hex.EncodeToString(sum[:]) || got.Summary != prefix {
			t.Fatalf("observation: %+v, %v", got, err)
		}
		if previous == got.OutputHash {
			t.Fatal("change beyond summary lost")
		}
		previous = got.OutputHash
	}
}

func TestWatchCheckCancellationNeverReturnsObservation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	raw, _ := json.Marshal(proto.RoutineCheckParams{Command: "printf evidence", Timeout: 120})
	got, err := executeRoutineCheck(ctx, raw, true)
	if !errors.Is(err, context.Canceled) || got.OutputHash != "" {
		t.Fatalf("cancelled observation: %+v, %v", got, err)
	}
}

func TestWatchCheckSplitMarkerHashesOnlyCommand(t *testing.T) {
	const marker = "boundary"
	for split := 0; split <= len(marker); split++ {
		output := routineCheckOutput{marker: []byte(marker), digest: sha256.New()}
		for _, part := range []string{"startup", marker[:split], marker[split:] + "stdout\nstderr"} {
			_, _ = output.Write([]byte(part))
		}
		sum := sha256.Sum256([]byte("stdout\nstderr"))
		if hex.EncodeToString(output.digest.Sum(nil)) != hex.EncodeToString(sum[:]) || string(output.summary) != "stdout\nstderr" {
			t.Fatalf("split %d lost output", split)
		}
	}
}

func TestWatchCheckMatchBeyondSummaryAcrossChunks(t *testing.T) {
	out := routineCheckOutput{marker: []byte("boundary"), digest: sha256.New(), match: []byte("finished")}
	for _, part := range []string{"startupboundary" + strings.Repeat("x", 4096) + "fin", "ished"} {
		_, _ = out.Write([]byte(part))
	}
	if !out.matched || len(out.summary) != 2048 {
		t.Fatal("full output match was limited to summary")
	}
}

func TestWatchCheckRefusesNinthExecution(t *testing.T) {
	for i := 0; i < proto.WatchCheckConcurrency; i++ {
		watchCheckSlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < proto.WatchCheckConcurrency; i++ {
			<-watchCheckSlots
		}
	}()
	raw, _ := json.Marshal(proto.RoutineCheckParams{Command: "printf must-not-run", Timeout: 30})
	result, err := watchCheck(t.Context(), raw)
	if err == nil || !strings.Contains(err.Error(), "concurrency limit") || result.OutputHash != "" {
		t.Fatalf("ninth check executed: %+v %v", result, err)
	}
}
