package wfsubagent_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

func p95(xs []time.Duration) time.Duration {
	cp := append([]time.Duration(nil), xs...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)) * 0.95)
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func sampleBatch(t *testing.T, rt *wfsubagent.Runtime, n int) time.Duration {
	t.Helper()
	start := time.Now()
	ids := make([]string, n)
	for i := 0; i < n; i++ {
		id, err := rt.Spawn(context.Background(), wfsubagent.SpawnReq{
			Parent: "p" + string(rune('a'+i)), Prompt: "x",
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	if _, err := rt.Wait(context.Background(), ids...); err != nil {
		t.Fatal(err)
	}
	return time.Since(start)
}

// BF-D5.5: 8 concurrent in-process subagents keep p95 within 2x of 1.
func TestP95ConcurrencyNoTwoX(t *testing.T) {
	runner := wfsubagent.FuncRunner(func(context.Context, wfsubagent.SpawnReq) (wfsubagent.Result, error) {
		time.Sleep(3 * time.Millisecond)
		return wfsubagent.Result{Output: "ok"}, nil
	})
	// Wall-clock batches are sensitive to unrelated load on the machine: a
	// noisy neighbour slows eight goroutines more than one. Retry the whole
	// measurement when it misses, so the assertion still fails on a genuine
	// regression but not on a transient stall.
	for attempt := 0; attempt < 3; attempt++ {
		one := wfsubagent.New(wfsubagent.Options{Runner: runner})
		eight := wfsubagent.New(wfsubagent.Options{Runner: runner, GlobalMax: 8, PerParentMax: 8})
		var s1, s8 []time.Duration
		for i := 0; i < 40; i++ {
			s1 = append(s1, sampleBatch(t, one, 1))
			s8 = append(s8, sampleBatch(t, eight, 8))
		}
		p1, p8 := p95(s1), p95(s8)
		t.Logf("attempt %d: p95 one=%s eight=%s ratio=%.2f", attempt, p1, p8, float64(p8)/float64(p1))
		if p8 < 2*p1 {
			return
		}
		if attempt == 2 {
			t.Fatalf("p95 degraded across 3 attempts: last one=%s eight=%s (2x limit)", p1, p8)
		}
	}
}
