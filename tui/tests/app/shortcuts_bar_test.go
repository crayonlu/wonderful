package app_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func setupShortcutsHarness(t *testing.T, width, height int) *harness {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return h
}

func bottomBarLine(t *testing.T, h *harness, width int) string {
	t.Helper()
	lines := assertFullWidthClearedRows(t, rawScreen(h), width)
	return ansi.Strip(lines[len(lines)-1])
}

func TestAppSessionShortcutsBarReflectsFocusAndWorking(t *testing.T) {
	const width = 80
	h := setupShortcutsHarness(t, width, 24)
	seedSession(h, "s1", "bar-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	footer := bottomBarLine(t, h, width)
	if !strings.Contains(footer, "fake/model") {
		t.Fatalf("footer missing model: %q", footer)
	}
	if strings.Contains(footer, "[SIMPLE]") {
		t.Fatalf("default mode must not show noisy [SIMPLE] tag: %q", footer)
	}
	for _, want := range []string{"Enter send", "? help"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("idle prompt footer missing %q: %q", want, footer)
		}
	}

	h.m.Update(tea.WindowSizeMsg{Width: 20, Height: 24})
	narrow := bottomBarLine(t, h, 20)
	if w := textutil.Width(narrow); w > 20 {
		t.Fatalf("narrow footer width = %d, want <= 20: %q", w, narrow)
	}
	if !strings.Contains(narrow, "Enter send") && !strings.Contains(narrow, "Enter") {
		t.Fatalf("narrow footer dropped pinned send hint: %q", narrow)
	}
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 24})

	seedSession(h, "s2", "work-session", "/tmp", "working")
	h.m.SelectSession("s2")
	working := bottomBarLine(t, h, width)
	if !strings.Contains(working, "^X stop") || !strings.Contains(working, "Enter steer") {
		t.Fatalf("working footer missing interrupt/steer: %q", working)
	}
	if strings.Contains(working, "Enter send") {
		t.Fatalf("working footer must not offer plain Enter send: %q", working)
	}

	h.key("esc")
	scrollback := bottomBarLine(t, h, width)
	for _, want := range []string{"↑/↓ scroll", "Esc home"} {
		if !strings.Contains(scrollback, want) {
			t.Fatalf("scrollback footer missing %q: %q", want, scrollback)
		}
	}

	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 7})
	short := assertFullWidthClearedRows(t, rawScreen(h), width)
	last := ansi.Strip(short[len(short)-1])
	if !strings.Contains(last, "fake/model") {
		t.Fatalf("short screen lost footer metadata: %q", last)
	}
	if strings.Contains(last, "[SIMPLE]") {
		t.Fatalf("short screen still rendered [SIMPLE]: %q", last)
	}
}

func TestAppDashboardAndHelpShortcutsBar(t *testing.T) {
	const width = 100
	h := setupShortcutsHarness(t, width, 24)

	dash := bottomBarLine(t, h, width)
	const wantDash = "Enter open · Ctrl+/ search · Ctrl+R rename · Ctrl+X archive · ? help"
	if !strings.Contains(dash, wantDash) {
		t.Fatalf("dashboard footer missing hints: %q", dash)
	}
	if strings.Contains(dash, "[SIMPLE]") {
		t.Fatalf("dashboard footer still shows [SIMPLE]: %q", dash)
	}

	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	narrowDash := bottomBarLine(t, h, 80)
	if !strings.Contains(narrowDash, "? help") {
		t.Fatalf("narrow dashboard footer lost ? help: %q", narrowDash)
	}
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 24})

	h.key("?")
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("help overlay did not open:\n%s", h.screen())
	}
	helpBar := bottomBarLine(t, h, width)
	if !strings.Contains(helpBar, "Esc close") {
		t.Fatalf("help bar missing Esc: %q", helpBar)
	}
	h.key("esc")
	if !strings.Contains(bottomBarLine(t, h, width), "? help") {
		t.Fatalf("dashboard hints not restored after help: %q", bottomBarLine(t, h, width))
	}

	seedSession(h, "s1", "help-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.key("esc")
	h.key("?")
	sessionHelpBar := bottomBarLine(t, h, width)
	if !strings.Contains(sessionHelpBar, "Esc close") {
		t.Fatalf("session help bar missing Esc: %q", sessionHelpBar)
	}
	h.key("esc")
	if !strings.Contains(bottomBarLine(t, h, width), "Esc home") {
		t.Fatalf("session scrollback hints not restored after help: %q", bottomBarLine(t, h, width))
	}
}
