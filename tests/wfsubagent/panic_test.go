package wfsubagent_test

import (
	"context"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// A panicking runner must not leak a quota slot: the runtime still accepts the
// next spawn and the failed one reports an error outcome.
func TestRunnerPanicReleasesQuota(t *testing.T) {
	panics := 0
	runner := wfsubagent.FuncRunner(func(context.Context, wfsubagent.SpawnReq) (wfsubagent.Result, error) {
		if panics == 0 {
			panics++
			panic("boom")
		}
		return wfsubagent.Result{Output: "ok", StopReason: wfsubagent.StopCompleted}, nil
	})
	rt := wfsubagent.New(wfsubagent.Options{Runner: runner, GlobalMax: 1, PerParentMax: 1})

	id, err := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Kind: wfsubagent.KindExplore, Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.Wait(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].StopReason != wfsubagent.StopError {
		t.Fatalf("panicking runner result = %+v", res)
	}

	// The single global slot must be free again.
	done := make(chan error, 1)
	go func() {
		id2, err := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Kind: wfsubagent.KindExplore, Name: "b"})
		if err == nil {
			_, err = rt.Wait(context.Background(), id2)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second spawn: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("quota leaked: second spawn blocked")
	}
}
