package app_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRealServerTUIModelPickerListsConfiguredModels gates the 0846 real path:
// real app.Model ↔ real wf-server, bare /model must show real model IDs (never
// "(no matching items)") and Enter must update the roster ModelID.
func TestRealServerTUIModelPickerListsConfiguredModels(t *testing.T) {
	t.Run("zero-config OpenAI env", func(t *testing.T) {
		sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, sseOpenAIText("ZERO_CONFIG_READY"))
		}))
		defer sse.Close()
		proc := startRealServer(t, sse.URL)
		h := newRealTUI(t, proc)

		h.runes("zero config task")
		h.key("enter")
		h.waitFor(func() bool {
			return strings.Contains(h.screen(), "ZERO_CONFIG_READY")
		}, "real zero-config turn")
		sid, _ := activeRosterRow(h)
		if sid == "" {
			t.Fatal("no session created")
		}

		h.runes("/model")
		h.key("enter")
		h.waitFor(func() bool {
			s := h.screen()
			return strings.Contains(s, "Choose model") && strings.Contains(s, "gpt-4o")
		}, "real model.list showing gpt-4o")
		if strings.Contains(h.screen(), "(no matching items)") {
			t.Fatalf("real model.list returned an empty catalogue:\n%s", h.screen())
		}
		h.key("enter")
		h.waitFor(func() bool {
			row, ok := h.rosterEntry(sid)
			return ok && row.ModelID == "gpt-4o"
		}, "roster ModelID updated after model picker Enter")
	})

	t.Run("explicit multi-provider config", func(t *testing.T) {
		sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, sseOpenAIText("CONFIGURED_READY"))
		}))
		defer sse.Close()
		cfg := fmt.Sprintf(`
[plugins.options.provider.goai]
default_model = "alpha/primary"

[plugins.options.provider.goai.providers.alpha]
kind = "openai"
model = "alpha/primary"
api_key_env = "OPENAI_API_KEY"
base_url = %q

[plugins.options.provider.goai.providers.beta]
kind = "openai"
model = "beta/secondary"
api_key_env = "OPENAI_API_KEY"
base_url = %q
`, sse.URL, sse.URL)
		proc := startRealServerWithConfig(t, sse.URL, cfg)
		h := newRealTUI(t, proc)

		h.runes("configured task")
		h.key("enter")
		h.waitFor(func() bool {
			return strings.Contains(h.screen(), "CONFIGURED_READY")
		}, "real configured turn")
		sid, _ := activeRosterRow(h)
		if sid == "" {
			t.Fatal("no session created")
		}

		h.runes("/model")
		h.key("enter")
		h.waitFor(func() bool {
			s := h.screen()
			return strings.Contains(s, "Choose model") &&
				strings.Contains(s, "alpha/primary") && strings.Contains(s, "beta/secondary")
		}, "real model.list showing configured provider models")
		if strings.Contains(h.screen(), "(no matching items)") {
			t.Fatalf("real model.list returned an empty catalogue:\n%s", h.screen())
		}
		h.key("down")
		h.key("enter")
		h.waitFor(func() bool {
			row, ok := h.rosterEntry(sid)
			return ok && row.ModelID == "beta/secondary"
		}, "roster ModelID updated to selected configured model")
	})
}
