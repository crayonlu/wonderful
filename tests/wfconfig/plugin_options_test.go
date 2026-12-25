package wfconfig_test

import (
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfconfig"
)

// Both spellings must resolve: the literal quoted key a user writes, and the
// nested table the policy stage's effective TOML emits.
func TestPluginOptionsAcceptsLiteralAndNestedForms(t *testing.T) {
	literal := `
[plugins.options."core.telemetry"]
enabled = true
dir = "/tmp/t"
`
	nested := `
[plugins.options.core.telemetry]
enabled = true
dir = "/tmp/t"
`
	for name, body := range map[string]string{"literal": literal, "nested": nested} {
		var doc map[string]any
		if err := toml.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sec, ok := wfconfig.PluginOptionsFromTable(doc, "core.telemetry")
		if !ok {
			t.Fatalf("%s form not found", name)
		}
		if sec["enabled"] != true || sec["dir"] != "/tmp/t" {
			t.Fatalf("%s form = %+v", name, sec)
		}
	}
	if _, ok := wfconfig.PluginOptionsFromTable(map[string]any{}, "core.telemetry"); ok {
		t.Fatal("empty document reported a section")
	}
}
