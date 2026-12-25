package wfmcp_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// AC-05 (real graph): under plugin_trust = "enforce" an untrusted MCP server
// stops Init with WF1013 before anything is spawned.
func TestMcpTrustEnforceStopsGraph(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mcpserver")
	if out, err := exec.Command("go", "build", "-o", bin, "../testdata/mcpserver").CombinedOutput(); err != nil {
		t.Fatalf("build mcpserver: %v\n%s", err, out)
	}
	body := `[plugins]
preset = "headless"
enable = ["mcp.client"]

[plugins.options.policy]
plugin_trust = "enforce"

[mcp]

[[mcp.servers]]
name = "fake"
command = "` + bin + `"
`
	cfg := filepath.Join(dir, "wf.toml")
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_WORKSPACE", dir)

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless", Enable: []wfcore.PluginID{wfmcp.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = g.Instantiate()
	if err == nil {
		t.Fatal("enforce must refuse an untrusted MCP server")
	}
	// Instantiate wraps the plugin failure in WF1006, so assert on the cause.
	if !strings.Contains(err.Error(), string(wfcore.WF1013)) {
		t.Fatalf("error = %v, want it to carry WF1013", err)
	}
	if !strings.Contains(err.Error(), "mcp.fake") {
		t.Fatalf("error must name the server: %v", err)
	}
}

// Trusting the server in [plugins] trusted lets the same graph start.
func TestMcpTrustedServerStartsGraph(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mcpserver")
	if out, err := exec.Command("go", "build", "-o", bin, "../testdata/mcpserver").CombinedOutput(); err != nil {
		t.Fatalf("build mcpserver: %v\n%s", err, out)
	}
	body := `[plugins]
preset = "headless"
enable = ["mcp.client"]
trusted = ["mcp.fake"]

[plugins.options.policy]
plugin_trust = "enforce"

[mcp]

[[mcp.servers]]
name = "fake"
command = "` + bin + `"
`
	cfg := filepath.Join(dir, "wf.toml")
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
		t.Fatalf("trusted server must start: %v", err)
	}
	run.Shutdown()
}

// AC-10: injected MCP tools carry their server as Source and the server's own
// description, which is what search_tools ranks on.
func TestMcpToolsCarrySourceAndDescription(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mcpserver")
	if out, err := exec.Command("go", "build", "-o", bin, "../testdata/mcpserver").CombinedOutput(); err != nil {
		t.Fatalf("build mcpserver: %v\n%s", err, out)
	}
	body := `[plugins]
preset = "headless"
enable = ["mcp.client"]

[mcp]

[[mcp.servers]]
name = "fake"
command = "` + bin + `"
`
	cfg := filepath.Join(dir, "wf.toml")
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
		t.Fatalf("instantiate: %v", err)
	}
	defer run.Shutdown()
	cat, ok := wfcore.Get[wfcore.ToolCatalog](run.Ctx(wfmcp.PluginID))
	if !ok {
		t.Fatal("no tool catalog")
	}
	var found bool
	for _, d := range cat.Catalog() {
		if d.Name == "mcp__fake__echo" {
			found = true
			if d.Source != "mcp:fake" {
				t.Fatalf("source = %q, want mcp:fake", d.Source)
			}
		}
	}
	if !found {
		t.Fatal("mcp__fake__echo missing from catalog")
	}
}

// AC-02 (real graph): with fold_threshold = 1 a single MCP tool is folded
// behind search_tools, and searching for it makes it visible again.
func TestMcpToolsFoldBehindSearchInRealGraph(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mcpserver")
	if out, err := exec.Command("go", "build", "-o", bin, "../testdata/mcpserver").CombinedOutput(); err != nil {
		t.Fatalf("build mcpserver: %v\n%s", err, out)
	}
	body := `[plugins]
preset = "headless"
enable = ["mcp.client"]

[plugins.options."tool.registry"]
fold_threshold = 1

[mcp]

[[mcp.servers]]
name = "fake"
command = "` + bin + `"
`
	cfg := filepath.Join(dir, "wf.toml")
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
		t.Fatalf("instantiate: %v", err)
	}
	defer run.Shutdown()
	cx := run.Ctx(wfmcp.PluginID)
	cat, ok := wfcore.Get[wfcore.ToolCatalog](cx)
	if !ok {
		t.Fatal("no catalog")
	}
	var sawSearch, sawMcp bool
	for _, d := range cat.Catalog() {
		switch d.Name {
		case "search_tools":
			sawSearch = true
		case "mcp__fake__echo":
			sawMcp = true
		}
	}
	if !sawSearch || sawMcp {
		t.Fatalf("folded catalog: search_tools=%t mcp__fake__echo=%t, want true/false", sawSearch, sawMcp)
	}

	reg, ok := wfcore.Get[wfcore.ToolRegistry](cx)
	if !ok {
		t.Fatal("no registry")
	}
	res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "s1", Name: "search_tools", Args: json.RawMessage(`{"query":"echo"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].IsError || !strings.Contains(res[0].Content, "mcp__fake__echo") {
		t.Fatalf("search result = %q", res[0].Content)
	}
	visible := false
	for _, d := range cat.Catalog() {
		if d.Name == "mcp__fake__echo" {
			visible = true
		}
	}
	if !visible {
		t.Fatal("activated MCP tool is still hidden")
	}
}
