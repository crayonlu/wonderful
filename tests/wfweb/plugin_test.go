package wfweb_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	_ "github.com/crayonlu/wonderful/internal/wftool"
	_ "github.com/crayonlu/wonderful/internal/wfweb"
)

func toolNames(t *testing.T) []string {
	t.Helper()
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{
		Enable: []wfcore.PluginID{"tool.registry", "tool.web"},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(run.Shutdown)
	reg, ok := wfcore.Get[wfcore.ToolRegistry](run.Ctx("tool.registry"))
	if !ok {
		t.Fatal("tool.registry did not provide a registry")
	}
	return reg.KnownNames()
}

func has(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestWebSearchToolRegistration(t *testing.T) {
	t.Run("no_provider", func(t *testing.T) {
		t.Setenv("WF_CONFIG", "")
		names := toolNames(t)
		if !has(names, "web_fetch") {
			t.Fatalf("web_fetch missing: %v", names)
		}
		if has(names, "web_search") {
			t.Fatalf("web_search must not register without a provider: %v", names)
		}
	})

	t.Run("with_provider", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		body := `[plugins.options.tool.web.search.providers.local]
endpoint = "https://search.example/api"
method = "GET"
request.mode = "query"
`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("WF_CONFIG", path)
		names := toolNames(t)
		if !has(names, "web_fetch") || !has(names, "web_search") {
			t.Fatalf("tools = %v", names)
		}
	})
}
