package wfrun_test

import (
	"context"
	"fmt"
	"runtime"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// BF-1002-04: 50 turns of a real graph stay within a fixed heap budget and do
// not grow without bound. RSS is approximated by MemStats.Sys; the reference
// comparison remains BF-D5.4.
func TestFiftyTurnMemoryBound(t *testing.T) {
	step := wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6}))
	step.RepeatLast = true
	p := wftestkit.StartFakeProvider(t, step)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	ctx := context.Background()

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 0; i < 50; i++ {
		if _, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
			Prompt: fmt.Sprintf("turn %d", i), SessionID: "mem-50", Model: "fake/model", MaxTurns: 1,
		}); err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("heap before=%dKB after=%dKB sys=%dKB", before.HeapAlloc/1024, after.HeapAlloc/1024, after.Sys/1024)
	const limit = 512 << 20
	if after.Sys > limit {
		t.Fatalf("Sys grew to %dMB, limit %dMB", after.Sys>>20, limit>>20)
	}
}
