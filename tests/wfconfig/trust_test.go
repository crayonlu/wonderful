package wfconfig_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfconfig"
)

// The trust policy must survive both config shapes the repo allows: the
// literal-key form ("[plugins.options.\"policy\"]") and the nested form
// ("[plugins.options.policy]") that the policy stage's effective TOML emits.
// These must go through the real TOML parser, otherwise the two cases are the
// same Go map and the test proves nothing.
func TestPluginTrustBothTableForms(t *testing.T) {
	cases := map[string]string{
		"literal": `[plugins]
trusted = ["mcp.github"]

[plugins.options."policy"]
plugin_trust = "enforce"
`,
		"nested": `[plugins]
trusted = ["mcp.github"]

[plugins.options.policy]
plugin_trust = "enforce"
`,
	}
	for name, body := range cases {
		dir := t.TempDir()
		p := filepath.Join(dir, "wf.toml")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		mode, trusted := wfconfig.PluginTrust(p)
		if mode != wfconfig.PluginTrustEnforce {
			t.Errorf("%s: mode = %q, want enforce", name, mode)
		}
		if len(trusted) != 1 || trusted[0] != "mcp.github" {
			t.Errorf("%s: trusted = %v", name, trusted)
		}
	}
}

func TestPluginTrustDefaultsToWarn(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "wf.toml")
	if err := os.WriteFile(p, []byte("[plugins]\npreset = \"headless\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mode, trusted := wfconfig.PluginTrust(p)
	if mode != wfconfig.PluginTrustWarn {
		t.Fatalf("mode = %q, want warn", mode)
	}
	if len(trusted) != 0 {
		t.Fatalf("trusted = %v, want empty", trusted)
	}
}

// [plugins] trusted must be an accepted key: without it the trust gate could
// never be configured and every external plugin would look untrusted.
func TestTrustedListValidates(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "wf.toml")
	if err := os.WriteFile(p, []byte("[plugins]\npreset = \"headless\"\ntrusted = [\"mcp.github\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := wfconfig.Load(wfconfig.Options{
		Home: dir, Cwd: dir, Env: map[string]string{}, UserFile: p, SkipManaged: true,
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := wfconfig.Validate(cfg); err != nil {
		t.Fatalf("trusted must validate: %v", err)
	}
}
