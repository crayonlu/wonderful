package wfcli_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
)

// AC-07: info reports the permission declaration and the config schema.
func TestPluginsInfoShowsPermissionsAndSchema(t *testing.T) {
	code, out, errOut := run("plugins", "info", "provider.goai", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var v struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Permissions struct {
			NetHosts []string `json:"net_hosts"`
			Secrets  bool     `json:"secrets"`
		} `json:"permissions"`
		ConfigSchema map[string]any `json:"config_schema"`
		External     bool           `json:"external"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("info is not JSON: %v\n%s", err, out)
	}
	if v.ID != "provider.goai" || v.Kind != "provider" {
		t.Fatalf("id/kind = %s/%s", v.ID, v.Kind)
	}
	if len(v.Permissions.NetHosts) == 0 || !v.Permissions.Secrets {
		t.Fatalf("provider permissions = %+v, want net+secrets", v.Permissions)
	}
	if !v.External {
		t.Fatal("provider.goai must be marked external (net+secrets)")
	}
	if len(v.ConfigSchema) == 0 {
		t.Fatal("config schema missing")
	}
}

func TestPluginsInfoUnknownExitsNonZero(t *testing.T) {
	code, _, errOut := run("plugins", "info", "does.not.exist")
	if code == 0 {
		t.Fatal("unknown plugin must exit non-zero")
	}
	if !strings.Contains(errOut, "unknown plugin") {
		t.Fatalf("stderr = %q", errOut)
	}
}

// AC-05 (CLI): audit lists built-in external reach and configured MCP servers
// with their trust state.
func TestPluginsAuditListsPermissionsAndTrust(t *testing.T) {
	dir := t.TempDir()
	cfg := writeConfig(t, dir, "wf.toml", `[plugins]
preset = "headless"
trusted = ["mcp.github"]

[plugins.options.policy]
plugin_trust = "enforce"

[mcp]

[[mcp.servers]]
name = "github"
command = "gh-mcp"

[[mcp.servers]]
name = "linear"
command = "linear-mcp"
`)
	t.Setenv("WF_CONFIG", cfg)

	code, out, errOut := run("plugins", "audit", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var payload struct {
		PluginTrust string `json:"plugin_trust"`
		Untrusted   int    `json:"untrusted"`
		Plugins     []struct {
			ID    string `json:"id"`
			Trust string `json:"trust"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("audit is not JSON: %v\n%s", err, out)
	}
	if payload.PluginTrust != "enforce" {
		t.Fatalf("plugin_trust = %q, want enforce", payload.PluginTrust)
	}
	if payload.Untrusted != 1 {
		t.Fatalf("untrusted = %d, want 1 (linear)", payload.Untrusted)
	}
	trust := map[string]string{}
	for _, p := range payload.Plugins {
		trust[p.ID] = p.Trust
	}
	if trust["mcp.github"] != "trusted" {
		t.Fatalf("mcp.github = %q, want trusted", trust["mcp.github"])
	}
	if trust["mcp.linear"] != "UNTRUSTED" {
		t.Fatalf("mcp.linear = %q, want UNTRUSTED", trust["mcp.linear"])
	}
	if trust["provider.goai"] != "built-in" {
		t.Fatalf("built-in trust = %q, want built-in", trust["provider.goai"])
	}
}

// AC-08: manifest is machine readable and covers every registered plugin.
func TestPluginsManifestCoversEveryPlugin(t *testing.T) {
	code, out, errOut := run("plugins", "manifest", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var payload struct {
		Schema  string `json:"schema"`
		Plugins []struct {
			ID          string         `json:"id"`
			Permissions map[string]any `json:"permissions"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("manifest is not JSON: %v", err)
	}
	if payload.Schema != "wf.plugins.manifest.v1" {
		t.Fatalf("schema = %q", payload.Schema)
	}
	got := map[string]bool{}
	for _, p := range payload.Plugins {
		if p.ID == "" {
			t.Fatal("manifest row without id")
		}
		got[p.ID] = true
	}
	for _, id := range []string{"core.registry", "tool.registry", "provider.goai", "mcp.client", "engine.default"} {
		if !got[id] {
			t.Errorf("manifest missing %s", id)
		}
	}
}

// AC-06: plan explains why each plugin is in (or out of) the graph.
func TestPluginsPlanReasons(t *testing.T) {
	dir := t.TempDir()
	cfg := writeConfig(t, dir, "wf.toml", `[plugins]
preset = "headless"
enable = ["tool.codemode"]
disable = ["hooks.claude-compat"]
`)
	code, out, errOut := run("plugins", "plan", "--config", cfg, "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var payload struct {
		Preset  string `json:"preset"`
		Plugins []struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			Reason string `json:"reason"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("plan is not JSON: %v", err)
	}
	if payload.Preset != "headless" {
		t.Fatalf("preset = %q", payload.Preset)
	}
	got := map[string]struct{ State, Reason string }{}
	for _, p := range payload.Plugins {
		got[p.ID] = struct{ State, Reason string }{p.State, p.Reason}
	}
	if g := got["tool.codemode"]; g.State != "enabled" || g.Reason != "enable" {
		t.Fatalf("tool.codemode = %+v, want enabled/enable", g)
	}
	if g := got["hooks.claude-compat"]; g.State != "disabled" || g.Reason != "disabled" {
		t.Fatalf("hooks.claude-compat = %+v, want disabled/disabled", g)
	}
	if g := got["core.registry"]; g.State != "enabled" || g.Reason != "kernel" {
		t.Fatalf("core.registry = %+v, want enabled/kernel", g)
	}
	if g := got["engine.default"]; g.Reason != "preset:headless" {
		t.Fatalf("engine.default reason = %q, want preset:headless", g.Reason)
	}
	if g := got["mcp.client"]; g.State == "enabled" && g.Reason == "" {
		t.Fatalf("mcp.client = %+v, want a reason", g)
	}
}

// AC-09: the external-plugin decision is recorded as an ADR. The check is
// structural on purpose: it guards against the decision being dropped, not its
// exact wording.
func TestExternalPluginADRExists(t *testing.T) {
	b, err := os.ReadFile("../../docs/adr/0006-external-plugins-via-mcp.md")
	if err != nil {
		t.Fatalf("ADR missing: %v", err)
	}
	body := string(b)
	for _, needle := range []string{"## Decision", "MCP", "dynamic plugin ABI"} {
		if !strings.Contains(body, needle) {
			t.Errorf("ADR does not mention %q", needle)
		}
	}
}
