package wfoutput_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	_ "github.com/crayonlu/wonderful/internal/wfoutput"
	_ "github.com/crayonlu/wonderful/internal/wftool"
)

func TestPluginRegistersRecallAndShaper(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	body := `[plugins.options.tool.output]
spill_dir = "` + filepath.Join(dir, "spill") + `"
max_inline_bytes = 512
head_bytes = 128
`
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", cfg)

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{
		Enable: []wfcore.PluginID{"tool.registry", "tool.output"},
	})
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
	found := false
	for _, n := range names {
		if n == "recall" {
			found = true
		}
	}
	if !found {
		t.Fatalf("recall not registered: %v", names)
	}
	registrar, ok := wfcore.Get[wfcore.ToolRegistrar](run.Ctx("tool.registry"))
	if !ok {
		t.Fatal("registrar missing")
	}
	if err := registrar.Register("big", bigTool{text: uniqueLines("row", 200)}); err != nil {
		t.Fatal(err)
	}
	res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "big", Args: json.RawMessage(`{}`), Index: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res[0].Content, "recall with token") {
		t.Fatalf("plugin shaper not installed: %q", res[0].Content)
	}
}
