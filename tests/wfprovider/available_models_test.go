package wfprovider_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// TestAvailableModelsFromEnvAndConfig verifies the live model catalogue behind
// model.list: zero-config OpenAI env yields gpt-4o, explicit multi-provider
// config exposes every configured model, and no secret values ever leak (0846).
func TestAvailableModelsFromEnvAndConfig(t *testing.T) {
	t.Run("zero-config OpenAI env", func(t *testing.T) {
		const secret = "sk-openai-super-secret-value"
		env := map[string]string{"OPENAI_API_KEY": secret}
		getenv := func(k string) string { return env[k] }
		got := wfprovider.AvailableModels("", "", "", getenv)
		if !reflect.DeepEqual(got, []string{"gpt-4o"}) {
			t.Fatalf("AvailableModels = %v, want [gpt-4o]", got)
		}
		for _, id := range got {
			if strings.Contains(id, secret) || strings.Contains(id, "API_KEY") {
				t.Fatalf("catalogue leaked a secret: %v", got)
			}
		}
	})

	t.Run("explicit multi-provider config", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		body := `
[plugins.options.provider.goai]
default_model = "cfg-default"

[plugins.options.provider.goai.providers.alpha]
kind = "openai"
model = "alpha/model-a"
api_key_env = "OPENAI_API_KEY"

[plugins.options.provider.goai.providers.beta]
kind = "openai"
model = "beta/model-b"
api_key = { credential = "provider/beta" }
`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{"OPENAI_API_KEY": "sk-leak-check", "ANTHROPIC_API_KEY": "sk-should-not-appear"}
		got := wfprovider.AvailableModels(path, "server-default", "session/model", func(k string) string { return env[k] })
		want := []string{"alpha/model-a", "beta/model-b", "cfg-default", "server-default", "session/model"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("AvailableModels = %v, want %v", got, want)
		}
		for _, id := range got {
			if strings.Contains(id, "sk-") || strings.Contains(id, "API_KEY") {
				t.Fatalf("catalogue leaked a secret: %v", got)
			}
		}
	})

	t.Run("explicit args are deduplicated and sorted", func(t *testing.T) {
		env := map[string]string{}
		got := wfprovider.AvailableModels("", "gpt-4o", "gpt-4o", func(k string) string { return env[k] })
		if !reflect.DeepEqual(got, []string{"gpt-4o"}) {
			t.Fatalf("AvailableModels = %v, want [gpt-4o]", got)
		}
	})
}
