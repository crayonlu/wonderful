package wfconfig_test

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

func TestValidateValueCodes(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["model"],
		"additionalProperties":false,"properties":{"model":{"type":"string"}}}`)
	if err := wfconfig.ValidateValue(schema, map[string]any{}, "x"); wfcore.CodeOf(err) != wfcore.WF1010 {
		t.Fatalf("missing = %v, want WF1010", err)
	}
	if err := wfconfig.ValidateValue(schema, map[string]any{"model": 1}, "x"); wfcore.CodeOf(err) != wfcore.WF1009 {
		t.Fatalf("type = %v, want WF1009", err)
	}
	if err := wfconfig.ValidateValue(schema, map[string]any{"model": "m", "bogus": 1}, "x"); wfcore.CodeOf(err) != wfcore.WF1008 {
		t.Fatalf("unknown = %v, want WF1008", err)
	}
	if err := wfconfig.ValidateValue(schema, map[string]any{"model": "m"}, "x"); err != nil {
		t.Fatalf("valid = %v", err)
	}
}

func TestUnknownPluginOptionKey(t *testing.T) {
	user := write(t, "[plugins.options.context.tokens]\nnope = 1\n")
	cfg, err := wfconfig.Load(opts(user, "", "", false, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := wfconfig.Validate(cfg); wfcore.CodeOf(err) != wfcore.WF1008 {
		t.Fatalf("option key = %v, want WF1008", err)
	}
}

// AC-6: every built-in plugin appears in the generated catalog and the
// committed file matches byte-for-byte.
func TestCatalogCoversBuiltins(t *testing.T) {
	b, err := wfconfig.CatalogJSON()
	if err != nil {
		t.Fatal(err)
	}
	var cat struct {
		Plugins []struct {
			ID string `json:"id"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(b, &cat); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range cat.Plugins {
		seen[p.ID] = true
	}
	for _, m := range wfcore.RegisteredMeta() {
		if !seen[string(m.ID)] {
			t.Errorf("catalog missing %s", m.ID)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func TestCatalogFileIsFresh(t *testing.T) {
	b, err := wfconfig.CatalogJSON()
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "docs", "config-catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(want)) != string(b) {
		w := strings.TrimSpace(string(want))
		i := 0
		for i < len(w) && i < len(b) && w[i] == b[i] {
			i++
		}
		t.Fatalf("catalog stale at %d: want=%q got=%q (len %d/%d)", i, w[max(0, i-30):min(len(w), i+30)], b[max(0, i-30):min(len(b), i+30)], len(w), len(b))
	}
}

// AC-9: a TOML parse error never echoes the offending source line or secret.
func TestCorruptTOMLNeverEchoesSource(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.toml")
	if err := os.WriteFile(bad, []byte("[plugins\napi_key = \"sk-super-secret\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := wfconfig.Load(opts(bad, "", "", false, nil))
	if err == nil {
		t.Fatal("corrupt TOML loaded")
	}
	if strings.Contains(err.Error(), "sk-super-secret") || strings.Contains(err.Error(), "api_key =") {
		t.Fatalf("error echoed source: %v", err)
	}
}

// AC-3: accepting a value is equivalent to the schema accepting it.
func TestValidateValueMatchesSchema(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["model"],
		"additionalProperties":false,"properties":{"model":{"type":"string"},"n":{"type":"integer"}}}`)
	compiler := jsonschema.NewCompiler()
	var doc any
	_ = json.Unmarshal(schema, &doc)
	if err := compiler.AddResource("wf://prop.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := compiler.Compile("wf://prop.json")
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 500; i++ {
		m := map[string]any{}
		if rng.Intn(2) == 1 {
			m["model"] = "m"
		}
		if rng.Intn(3) == 0 {
			m["n"] = rng.Intn(10)
		}
		if rng.Intn(5) == 0 {
			m["bogus"] = 1
		}
		if rng.Intn(7) == 0 {
			m["model"] = 1
		}
		want := sch.Validate(m) == nil
		got := wfconfig.ValidateValue(schema, m, "x") == nil
		if got != want {
			t.Fatalf("validate=%v schema=%v value=%v", got, want, m)
		}
	}
}
