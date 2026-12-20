package wfcli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := wfcli.Run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func writeConfig(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

type fakePlugin struct{ meta wfcore.PluginMeta }

func (p *fakePlugin) Meta() wfcore.PluginMeta      { return p.meta }
func (p *fakePlugin) Init(*wfcore.PluginCtx) error { return nil }
func (p *fakePlugin) Shutdown()                    {}

func registerFake(id string, kind wfcore.PluginKind, req ...wfcore.PluginID) {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{ID: wfcore.PluginID(id), Version: "1.0.0", Kind: kind, ABI: wfcore.PluginABI, Requires: req}
		},
		New: func() wfcore.Plugin { return &fakePlugin{} },
	})
}

func TestListJSONListsAllBuiltins(t *testing.T) {
	wfcore.ResetRegistryForTest()
	code, out, errs := run("plugins", "list", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var items []struct {
		ID       string   `json:"id"`
		Version  string   `json:"version"`
		Kind     string   `json:"kind"`
		Requires []string `json:"requires"`
		Features []string `json:"features"`
		State    string   `json:"state"`
	}
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("bad json: %v\n%s", err, out)
	}
	found := false
	for _, it := range items {
		if it.ID == "core.registry" {
			found = true
			if it.Version == "" || it.Kind != "kernel" || it.State != "available" {
				t.Fatalf("bad core.registry item: %+v", it)
			}
		}
	}
	if !found {
		t.Fatal("core.registry missing from list --json")
	}
	if len(items) != len(wfcore.RegisteredMeta()) {
		t.Fatalf("list count %d != registered %d", len(items), len(wfcore.RegisteredMeta()))
	}
}

func TestGraphJSONMatchesFixture(t *testing.T) {
	wfcore.ResetRegistryForTest()
	dir := t.TempDir()
	cfg := writeConfig(t, dir, "minimal.toml", "[plugins]\npreset = \"minimal\"\n")
	code, out, errs := run("plugins", "graph", "--json", "--config", cfg)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	golden, err := os.ReadFile(filepath.Join("..", "testdata", "plugins", "graph-minimal.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != strings.TrimSpace(string(golden)) {
		t.Fatalf("graph json mismatch:\n got %s\nwant %s", strings.TrimSpace(out), strings.TrimSpace(string(golden)))
	}
}

func TestUnknownEnabledIsExit1WithWF1001(t *testing.T) {
	wfcore.ResetRegistryForTest()
	dir := t.TempDir()
	cfg := writeConfig(t, dir, "bad.toml", "[plugins]\nenable = [\"no.such.plugin\"]\n")
	code, _, errs := run("plugins", "check", cfg)
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr=%q", code, errs)
	}
	if !strings.Contains(errs, "WF1001") {
		t.Fatalf("stderr must contain WF1001: %q", errs)
	}
}

func TestMissingDependencyIsWF1002AndSuggests(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake("x.needs", wfcore.KindTool, "x.dep")
	dir := t.TempDir()
	cfg := writeConfig(t, dir, "needs.toml", "[plugins]\nenable = [\"x.needs\"]\n")
	code, _, errs := run("plugins", "check", cfg)
	if code != 1 || !strings.Contains(errs, "WF1002") || !strings.Contains(errs, "x.dep") {
		t.Fatalf("want exit 1 / WF1002 / x.dep; got code=%d stderr=%q", code, errs)
	}
}

func TestDiffReportsAddedAndRemoved(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake("x.one", wfcore.KindTool)
	registerFake("x.two", wfcore.KindProvider)
	dir := t.TempDir()
	a := writeConfig(t, dir, "a.toml", "[plugins]\nenable = [\"x.one\"]\n")
	b := writeConfig(t, dir, "b.toml", "[plugins]\nenable = [\"x.two\"]\n")
	code, out, errs := run("plugins", "diff", a, b)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if !strings.Contains(out, "added: x.two") || !strings.Contains(out, "removed: x.one") {
		t.Fatalf("diff output missing added/removed:\n%s", out)
	}
	// same graph => empty output
	code2, out2, _ := run("plugins", "diff", a, a)
	if code2 != 0 || strings.TrimSpace(out2) != "" {
		t.Fatalf("same diff must be empty: code=%d out=%q", code2, out2)
	}
}
