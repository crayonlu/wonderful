package wftool_test

import (
	"os"
	"strings"
	"testing"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// Every built-in tool must carry its own description so `search_tools`, the
// prompt tool list and `wf plugins manifest` all see it without a side table.
func TestBuiltinToolsDescribeThemselves(t *testing.T) {
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{
		Preset: "headless",
		Enable: []wfcore.PluginID{"team.taskboard", "subagent.inproc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatalf("instantiate: %v", err)
	}
	defer run.Shutdown()
	cat, ok := wfcore.Get[wfcore.ToolCatalog](run.Ctx(wftool.PluginID))
	if !ok {
		t.Fatal("registry does not provide ToolCatalog")
	}
	docs := cat.Catalog()
	if len(docs) < 10 {
		t.Fatalf("expected a populated catalog, got %d", len(docs))
	}
	for _, d := range docs {
		if strings.TrimSpace(d.Description) == "" {
			t.Errorf("tool %q has an empty Description", d.Name)
		}
		if strings.HasPrefix(d.Description, "Tool ") {
			t.Errorf("tool %q fell back to a generic description %q", d.Name, d.Description)
		}
	}
}

// Structural guard: the provider must not keep a name->description side table
// for built-in tools. A name added to a map there would drift from the tool.
func TestProviderHasNoToolDescriptionTable(t *testing.T) {
	b, err := os.ReadFile("../../internal/wfprovider/tool_descriptions.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "toolDescriptions = map") {
		t.Fatal("tool_descriptions.go still defines a name->description map; descriptions belong on the tools")
	}
}
