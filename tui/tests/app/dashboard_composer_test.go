package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func clickDashComposer(h *harness) {
	t := h.t
	lines := strings.Split(h.screen(), "\n")
	y := -1
	for i, l := range lines {
		if strings.Contains(l, "Start a task") {
			y = i
		}
	}
	if y < 0 {
		t.Fatal("Start a task composer not visible:\n" + h.screen())
	}
	_, cmd := h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 12, Y: y})
	h.m.RunCmd(cmd)
}

func linesLast(sc string) string {
	parts := strings.Split(strings.TrimRight(sc, "\n"), "\n")
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func TestDashboardComposerSlashPaletteAndGlobalCommands(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "row session", "/tmp", "idle")
	h.m.SelectSession("s1")
	pressKey(h, tea.KeyPressMsg{Code: '\\', Text: "\\", Mod: tea.ModCtrl}) // Ctrl+\ back to Dashboard

	clickDashComposer(h)
	if !strings.Contains(h.screen(), "▏Start a task…") {
		t.Fatalf("click did not focus Dashboard composer:\n%s", h.screen())
	}
	h.runes("/")
	sc := h.screen()
	if !strings.Contains(sc, "❯ /compact") || strings.Contains(sc, "Filter sessions…") {
		t.Fatalf("typing / in focused Dashboard composer did not open slash palette:\n%s", sc)
	}
	if footer := linesLast(h.screen()); !strings.Contains(footer, "Enter run") {
		t.Fatalf("Dashboard composer footer did not adapt to slash draft: %q", footer)
	}

	h.runes("settings")
	if !strings.Contains(h.screen(), "/settings") {
		t.Fatalf("typing settings did not filter slash palette:\n%s", h.screen())
	}
	h.key("enter")
	if !strings.Contains(h.screen(), "Settings") {
		t.Fatalf("/settings on Dashboard composer did not open Settings modal:\n%s", h.screen())
	}
	if h.m.State().View != reducer.ViewDashboard || h.rpc.callCount("session/new") != 0 || h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("/settings leaked into new session prompt: view=%v new=%d prompt=%d",
			h.m.State().View, h.rpc.callCount("session/new"), h.rpc.callCount("session/prompt"))
	}
	h.key("esc") // close Settings

	// /theme dark typed directly into Dashboard composer runs locally on Enter.
	clickDashComposer(h)
	h.runes("/theme dark")
	if footer := linesLast(h.screen()); !strings.Contains(footer, "Enter run") {
		t.Fatalf("footer for /theme dark should say Enter run: %q", footer)
	}
	h.key("enter")
	if !strings.Contains(h.screen(), "Theme: dark") {
		t.Fatalf("/theme dark did not apply locally on Dashboard:\n%s", h.screen())
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatal("theme command was sent as model prompt")
	}

	// Unknown slash command shows notice and never spawns session/prompt.
	clickDashComposer(h)
	h.runes("/definitely-not-a-cmd")
	h.key("enter")
	if !strings.Contains(h.screen(), "Unknown command") {
		t.Fatalf("unknown Dashboard slash did not show notice:\n%s", h.screen())
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatal("unknown slash command leaked to session/prompt")
	}
}

func TestDashboardComposerAtCompletionAndDraftKeys(t *testing.T) {
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "alpha.go"), []byte("package a\n"), 0o600)
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "row-cwd", ws, "idle")

	clickDashComposer(h)
	h.runes("look at @al")
	sc := h.screen()
	if !strings.Contains(sc, "@ files") || !strings.Contains(sc, "alpha.go") {
		t.Fatalf("@ completion did not open on Dashboard composer:\n%s", sc)
	}
	h.key("tab")
	if !strings.Contains(h.screen(), "@alpha.go ") {
		t.Fatalf("Tab did not complete @ file into Dashboard draft:\n%s", h.screen())
	}

	if footer := linesLast(h.screen()); !strings.Contains(footer, "Enter send") {
		t.Fatalf("plain task draft footer should show Enter send: %q", footer)
	}

	pressKey(h, tea.KeyPressMsg{Code: 'c', Text: "c", Mod: tea.ModCtrl})
	sc = h.screen()
	if strings.Contains(sc, "@alpha.go") {
		t.Fatalf("Ctrl+C did not clear Dashboard draft:\n%s", sc)
	}

	// Free-text task Enter still dispatches to a new session (existing contract).
	h.runes("do something real")
	h.key("enter")
}
