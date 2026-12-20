package wfplan_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfplan"
	_ "github.com/crayonlu/wonderful/internal/wftool"
)

func TestPlanGuardInstalledOnRegistry(t *testing.T) {
	t.Setenv("WF_WORKSPACE", t.TempDir())
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"tool.registry", wfplan.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	defer run.Shutdown()
	gate, ok := wfcore.Get[*wfplan.Gate](run.Ctx(wfplan.PluginID))
	if !ok {
		t.Fatal("gate not provided")
	}
	if err := gate.Enter("goal"); err != nil {
		t.Fatal(err)
	}
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](run.Ctx("tool.registry"))
	if !ok {
		t.Fatal("registrar missing")
	}
	if err := reg.Register("write", fakeTool{readOnly: false}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register("read", fakeTool{readOnly: true}); err != nil {
		t.Fatal(err)
	}
	exec, _ := wfcore.Get[wfcore.ToolRegistry](run.Ctx("tool.registry"))
	res, err := exec.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "write", Args: []byte(`{}`), Index: 0}})
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].IsError || res[0].Content == "" || !contains(res[0].Content, "WF3602") {
		t.Fatalf("write guard result = %+v", res[0])
	}
	res, err = exec.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c2", Name: "read", Args: []byte(`{}`), Index: 0}})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].IsError {
		t.Fatalf("read should pass: %+v", res[0])
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
