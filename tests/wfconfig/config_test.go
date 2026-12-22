package wfconfig_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "cfg.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func opts(user, project, managed string, trust bool, env map[string]string) wfconfig.Options {
	o := wfconfig.DefaultOptions()
	o.UserFile = user
	o.ProjectFile = project
	o.ManagedFiles = nil
	if managed != "" {
		o.ManagedFiles = []string{managed}
	}
	o.TrustProject = trust
	if env == nil {
		env = map[string]string{}
	}
	o.Env = env
	return o
}

func TestFourLayerMerge(t *testing.T) {
	user := write(t, "[plugins]\npreset = \"coding\"\n")
	project := write(t, "[plugins]\npreset = \"headless\"\n")
	managed := write(t, "[policy]\ntrust_project_config = false\n")
	cfg, err := wfconfig.Load(opts(user, project, managed, true, nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Preset != "headless" {
		t.Fatalf("preset = %q", cfg.Preset)
	}
	p := cfg.Provenance["plugins.preset"]
	if p.Source != wfconfig.LayerProject || p.OverriddenBy != wfconfig.LayerUser {
		t.Fatalf("provenance = %+v", p)
	}
	if v, _ := wfconfig.Lookup(cfg, "policy.trust_project_config"); v != false {
		t.Fatalf("managed value = %v", v)
	}
}

func TestManagedPinConflict(t *testing.T) {
	user := write(t, "[policy]\ntrust_project_config = true\n")
	managed := write(t, "[policy]\ntrust_project_config = false\n")
	_, err := wfconfig.Load(opts(user, "", managed, false, nil))
	if wfcore.CodeOf(err) != wfcore.WF1011 {
		t.Fatalf("err = %v, want WF1011", err)
	}
}

func TestInterpolation(t *testing.T) {
	user := write(t, "[plugins.options.provider.goai]\nbase_url = \"${HOST}/v1\"\n")
	managed := write(t, "[policy]\ntrust_project_config = false\nnote = \"$HOST\"\n")
	cfg, err := wfconfig.Load(opts(user, "", managed, false, map[string]string{"HOST": "https://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := wfconfig.Lookup(cfg, "plugins.options.provider.goai.base_url"); v != "https://x/v1" {
		t.Fatalf("base_url = %v", v)
	}
	if v, _ := wfconfig.Lookup(cfg, "policy.note"); v != "$HOST" {
		t.Fatalf("managed note = %v", v)
	}
	if _, err := wfconfig.Load(opts(write(t, "[plugins.options.provider.goai]\nkey = \"$MISSING\"\n"), "", "", false, nil)); wfcore.CodeOf(err) != wfcore.WF1009 {
		t.Fatalf("missing env = %v, want WF1009", err)
	}
}

func TestProjectLayerTrustGate(t *testing.T) {
	project := write(t, "[plugins]\npreset = \"headless\"\n")
	cfg, err := wfconfig.Load(opts("", project, "", false, nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Preset != "" {
		t.Fatalf("untrusted project preset = %q", cfg.Preset)
	}
	cfg, err = wfconfig.Load(opts("", project, "", true, nil))
	if err != nil || cfg.Preset != "headless" {
		t.Fatalf("trusted project = %+v, %v", cfg, err)
	}
}

func TestUnknownKeyAndPreset(t *testing.T) {
	cfg, err := wfconfig.Load(opts(write(t, "[plugins]\nbogus = 1\n"), "", "", false, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := wfconfig.Validate(cfg); wfcore.CodeOf(err) != wfcore.WF1008 {
		t.Fatalf("unknown key = %v, want WF1008", err)
	}
	cfg, err = wfconfig.Load(opts(write(t, "[plugins]\npreset = \"nope\"\n"), "", "", false, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := wfconfig.Validate(cfg); wfcore.CodeOf(err) != wfcore.WF1012 {
		t.Fatalf("unknown preset = %v, want WF1012", err)
	}
}

func TestDumpRedactsSecrets(t *testing.T) {
	user := write(t, "[plugins.options.provider.goai.providers.q]\napi_key = \"sk-literal-secret\"\n")
	cfg, err := wfconfig.Load(opts(user, "", "", false, nil))
	if err != nil {
		t.Fatal(err)
	}
	b, err := wfconfig.Dump(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sk-literal-secret") || !strings.Contains(string(b), "<redacted>") {
		t.Fatalf("dump = %s", b)
	}
	if wfconfig.Secret("x").String() != "<redacted>" {
		t.Fatal("Secret renders its value")
	}
}

// AC-9: an unreadable managed layer fails closed.
func TestManagedUnreadableFailsClosed(t *testing.T) {
	dir := t.TempDir() // a directory is not a readable TOML file
	o := wfconfig.DefaultOptions()
	o.UserFile = ""
	o.ProjectFile = ""
	o.TrustProject = false
	o.ManagedFiles = []string{dir}
	if _, err := wfconfig.Load(o); err == nil {
		t.Fatal("unreadable managed layer was ignored")
	}
}

// AC-10: loading twice yields the same effective table and dump bytes.
func TestLoadIsDeterministic(t *testing.T) {
	user := write(t, "[plugins]\npreset = \"headless\"\n[plugins.options.context.tokens]\ncalibrate = true\n")
	first, err := wfconfig.Load(opts(user, "", "", false, nil))
	if err != nil {
		t.Fatal(err)
	}
	second, err := wfconfig.Load(opts(user, "", "", false, nil))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := wfconfig.Dump(first)
	b, _ := wfconfig.Dump(second)
	if string(a) != string(b) {
		t.Fatalf("dump differs:\n%s\n%s", a, b)
	}
}
