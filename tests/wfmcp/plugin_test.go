package wfmcp_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// Regression: the plugin must declare its dependency on tool.registry. Without
// the Requires edge it can initialise first and fail with WF6600
// (mcp_registry_missing) in a real graph.
func TestMcpPluginInitializesAfterRegistry(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mcpserver")
	if out, err := exec.Command("go", "build", "-o", bin, "../testdata/mcpserver").CombinedOutput(); err != nil {
		t.Fatalf("build mcpserver: %v\n%s", err, out)
	}
	cfg := filepath.Join(dir, "wf.toml")
	body := `[plugins]
preset = "headless"
enable = ["mcp.client"]

[mcp]

[[mcp.servers]]
name = "fake"
command = "` + bin + `"
`
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_WORKSPACE", dir)

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless", Enable: []wfcore.PluginID{wfmcp.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatalf("instantiate with mcp.client: %v", err)
	}
	defer run.Shutdown()
	reg, ok := wfcore.Get[wfcore.ToolRegistry](run.Ctx(wfmcp.PluginID))
	if !ok {
		t.Fatal("no tool registrar")
	}
	found := false
	for _, name := range reg.KnownNames() {
		if name == "mcp__fake__echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mcp tool not injected; known=%v", reg.KnownNames())
	}
	_ = context.Background()
}
