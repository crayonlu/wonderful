package wfask_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcore"
	_ "github.com/crayonlu/wonderful/internal/wftool"
)

func TestAskPluginRegistersTool(t *testing.T) {
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"tool.registry", wfask.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	defer run.Shutdown()
	reg, ok := wfcore.Get[wfcore.ToolRegistry](run.Ctx("tool.registry"))
	if !ok {
		t.Fatal("registry missing")
	}
	names := reg.KnownNames()
	sort.Strings(names)
	if strings.Join(names, ",") != "ask_user" {
		t.Fatalf("names = %v", names)
	}
}

func TestAskToolRequiresUserInteraction(t *testing.T) {
	tool := wfask.AskTool{}
	if !tool.RequiresUserInteraction() || !tool.IsReadOnly() {
		t.Fatalf("ask tool flags wrong")
	}
}
