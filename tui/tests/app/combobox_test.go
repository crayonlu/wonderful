package app_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestAppSlashTabOpensModelPicker verifies that Tab/Enter on /model in the
// slash palette opens the picker directly instead of leaving "/model " (0846).
func TestAppSlashTabOpensModelPicker(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "picker-tab-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/model")
	h.key("tab")
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("Tab left draft %q, want empty", got)
	}
	if len(h.rpc.opCalls("model.list")) != 1 {
		t.Fatalf("Tab did not call model.list: %+v", h.rpc.opCalls("model.list"))
	}
	screen := h.screen()
	for _, want := range []string{"Choose model", "fake/model", "gpt-4o"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("model picker missing %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "› /model ") {
		t.Fatalf("picker left a hand-typed argument draft:\n%s", screen)
	}
	h.key("esc")

	// Enter on the highlighted /model palette entry also opens the picker.
	h.runes("/model")
	h.key("enter")
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("Enter left draft %q, want empty", got)
	}
	if !strings.Contains(h.screen(), "Choose model") || len(h.rpc.opCalls("model.list")) != 2 {
		t.Fatalf("Enter did not open the model picker:\n%s", h.screen())
	}
}

// TestAppModelArgumentComboboxFiltersAndApplies verifies the combobox shown
// above the composer after typing "/model " (0846 §3.2).
func TestAppModelArgumentComboboxFiltersAndApplies(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "arg-combo-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/model ")
	screen := h.screen()
	for _, want := range []string{"/ model", "fake/model", "claude-sonnet-4-5", "gpt-4o"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("argument combobox missing %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "Choose model") {
		t.Fatalf("argument combobox should be inline, not a centered modal:\n%s", screen)
	}

	h.runes("gpt")
	screen = h.screen()
	if !strings.Contains(screen, "▌   gpt-4o") || strings.Contains(screen, "claude-sonnet-4-5") ||
		strings.Contains(screen, "    fake/model") {
		t.Fatalf("argument combobox did not filter by text after space:\n%s", screen)
	}
	h.key("enter")
	calls := h.rpc.opCalls("model.set")
	if len(calls) != 1 {
		t.Fatalf("Enter did not apply highlighted item: %+v", calls)
	}
	args, _ := json.Marshal(calls[0].Params["args"])
	if string(args) != `{"model":"gpt-4o"}` {
		t.Fatalf("model.set args = %s", args)
	}
}

// TestAppThemePickerSelectsNamedTheme verifies the four-theme combobox marks
// the current theme and applies the selected theme to the footer (0846).
func TestAppThemePickerSelectsNamedTheme(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.writeConfig("[ui]\ntheme = \"wonderful-night\"\n")
	h.rebuild()
	h.ready()
	seedSession(h, "s1", "theme-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/theme")
	h.key("enter")
	screen := h.screen()
	for _, want := range []string{"Choose theme", "● wonderful-night",
		"wonderful-day", "tokyo-night", "terminal"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("theme picker missing %q:\n%s", want, screen)
		}
	}
	h.key("down")
	h.key("down")
	h.key("enter")
	if strings.Contains(h.screen(), "Choose theme") {
		t.Fatalf("theme picker did not close:\n%s", h.screen())
	}
	if !strings.Contains(h.screen(), "[SIMPLE] tokyo-night") {
		t.Fatalf("footer did not reflect selected theme:\n%s", h.screen())
	}

	// Direct /theme <name> still applies without opening the picker.
	h.runes("/theme wonderful-day")
	h.key("enter")
	if !strings.Contains(h.screen(), "[SIMPLE] wonderful-day") ||
		strings.Contains(h.screen(), "Choose theme") {
		t.Fatalf("direct /theme <name> did not apply:\n%s", h.screen())
	}
}

// TestAppModelPickerAcceptsCustomFilter verifies combobox custom-value
// submission and the empty-filter hint when no models are available (0846).
func TestAppModelPickerAcceptsCustomFilter(t *testing.T) {
	h := newHarness(t, nil)
	h.rpc.setHandler("_com.wonderful/op/call", func(params map[string]any) any {
		op, _ := params["op"].(string)
		switch op {
		case "model.list":
			return map[string]any{"ok": true, "result": map[string]any{"models": []string{}}}
		case "model.set":
			args, _ := json.Marshal(params["args"])
			return map[string]any{"ok": true, "result": json.RawMessage(args)}
		default:
			return map[string]any{"ok": true, "result": map[string]any{}}
		}
	})
	h.ready()
	seedSession(h, "s1", "custom-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/model")
	h.key("enter")
	screen := h.screen()
	if !strings.Contains(screen, "Choose model") || !strings.Contains(screen, "type a custom ID") {
		t.Fatalf("empty catalogue hint missing:\n%s", screen)
	}
	// Empty filter + empty list keeps the picker open with zero RPC calls.
	h.key("enter")
	if !strings.Contains(h.screen(), "Choose model") || len(h.rpc.opCalls("model.set")) != 0 {
		t.Fatalf("empty filter must keep picker open:\n%s", h.screen())
	}

	h.runes("custom/model-id")
	screen = h.screen()
	if !strings.Contains(screen, `Enter applies "custom/model-id" as custom value`) {
		t.Fatalf("custom-value hint missing:\n%s", screen)
	}
	h.key("enter")
	calls := h.rpc.opCalls("model.set")
	if len(calls) != 1 {
		t.Fatalf("Enter did not submit custom filter: %+v", calls)
	}
	args, _ := json.Marshal(calls[0].Params["args"])
	if string(args) != `{"model":"custom/model-id"}` {
		t.Fatalf("model.set args = %s", args)
	}
}
