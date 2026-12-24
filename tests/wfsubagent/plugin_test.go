package wfsubagent_test

import (
	"context"
	"testing"
	"time"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// Regression: subagent.inproc provided the runtime but registered no tools, so
// `wf run` could not spawn anything even with the plugin enabled.
func TestSubagentPluginRegistersTools(t *testing.T) {
	t.Setenv("WF_CONFIG", "")
	t.Setenv("WF_WORKSPACE", t.TempDir())
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{
		Preset: "headless", Enable: []wfcore.PluginID{wfsubagent.PluginID},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	defer run.Shutdown()
	reg, ok := wfcore.Get[wfcore.ToolRegistry](run.Ctx(wfsubagent.PluginID))
	if !ok {
		t.Fatal("no tool registry")
	}
	have := map[string]bool{}
	for _, n := range reg.KnownNames() {
		have[n] = true
	}
	for _, want := range []string{"spawn_task", "wait_task", "send_task", "stop_task", "list_tasks"} {
		if !have[want] {
			t.Fatalf("tool %s missing; known=%v", want, reg.KnownNames())
		}
	}
}

// Regression: spawn must outlive the call that started it. The engine cancels
// the tool-batch context right after the spawn tool returns; a finished child
// was then mislabelled aborted.
func TestSpawnOutlivesCallerCancellation(t *testing.T) {
	rt := wfsubagent.New(wfsubagent.Options{
		Runner: wfsubagent.FuncRunner(func(ctx context.Context, req wfsubagent.SpawnReq) (wfsubagent.Result, error) {
			// A real runner detaches from the caller's cancellation.
			time.Sleep(30 * time.Millisecond)
			return wfsubagent.Result{Output: "ALPHA", Usage: 10}, nil
		}),
	})
	ctx, cancel := context.WithCancel(context.Background())
	id, err := rt.Spawn(ctx, wfsubagent.SpawnReq{Prompt: "say ALPHA"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	res, err := rt.Wait(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].StopReason != wfsubagent.StopCompleted || res[0].Output != "ALPHA" {
		t.Fatalf("result = %+v, want completed/ALPHA", res)
	}
	if res[0].Usage != 10 {
		t.Fatalf("usage = %d", res[0].Usage)
	}
}
