package wfrun_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// BF-D1.1: two runs from the same initial state serialize byte-identical
// provider requests, so a replay sends the recorded bytes.
func TestReplayRequestBytesEqual(t *testing.T) {
	sse := wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(sse), wftestkit.TextStep(sse))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	ctx := context.Background()

	for _, id := range []string{"replay-a", "replay-b"} {
		if _, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
			Prompt: "hi", SessionID: id, Model: "fake/model", MaxTurns: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	bodies := p.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("requests = %d, want 2", len(bodies))
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("request bytes differ:\n%s\n%s", bodies[0], bodies[1])
	}
}
