package wfsearch_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsearch"
	_ "github.com/crayonlu/wonderful/internal/wftool"
)

func TestSearchPluginRegistersTools(t *testing.T) {
	t.Setenv("WF_WORKSPACE", t.TempDir())
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"tool.registry", wfsearch.PluginID}})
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
	if strings.Join(names, ",") != "filename_search,glob,grep,list_dir" {
		t.Fatalf("names = %v", names)
	}
}
