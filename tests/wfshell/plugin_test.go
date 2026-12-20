package wfshell_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfshell"
	_ "github.com/crayonlu/wonderful/internal/wftool"
)

func TestShellPluginRegistersTools(t *testing.T) {
	t.Setenv("WF_WORKSPACE", t.TempDir())
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"tool.registry", wfshell.PluginID}})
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
	if strings.Join(names, ",") != "run_shell,stop_job,wait_job" {
		t.Fatalf("names = %v", names)
	}
}
