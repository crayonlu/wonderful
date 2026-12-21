package wfsubagent_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

func benchSubagents(b *testing.B, concurrency int) {
	rt := wfsubagent.New(wfsubagent.Options{Runner: wfsubagent.FuncRunner(func(context.Context, wfsubagent.SpawnReq) (wfsubagent.Result, error) {
		return wfsubagent.Result{Output: "ok"}, nil
	})})
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ids := make([]string, concurrency)
		for j := 0; j < concurrency; j++ {
			ids[j], _ = rt.Spawn(ctx, wfsubagent.SpawnReq{Parent: "p" + string(rune('0'+j)), Prompt: "x"})
		}
		rt.Wait(ctx, ids...)
	}
}

func BenchmarkSubagentSpawnWait1(b *testing.B) { benchSubagents(b, 1) }
func BenchmarkSubagentSpawnWait8(b *testing.B) { benchSubagents(b, 8) }
