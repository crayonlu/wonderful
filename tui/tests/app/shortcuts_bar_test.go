package app_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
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

	lines := assertFullWidthClearedRows(t, rawScreen(h), width)
	status := ansi.Strip(lines[len(lines)-2])
	if !strings.Contains(status, "fake/model") || !strings.Contains(status, "[SIMPLE] wonderful-night") {
		t.Fatalf("status line missing model/theme above shortcuts bar: %q", status)
	}
	if !strings.Contains(lines[len(lines)-2], backgroundRGB(theme.Dark().Bg)) {
		t.Fatalf("status line lacks theme background: %q", lines[len(lines)-2])
	}
	bar := ansi.Strip(lines[len(lines)-1])
	for _, want := range []string{"Enter:send", "?:help"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("idle prompt shortcuts bar missing %q: %q", want, bar)
		}
	}

	// Narrow width keeps pinned hints without overflowing visible columns.
	h.m.Update(tea.WindowSizeMsg{Width: 20, Height: 24})
	narrow := bottomBarLine(t, h, 20)
	if w := textutil.Width(narrow); w > 20 {
		t.Fatalf("narrow bar width = %d, want <= 20: %q", w, narrow)
	}
	if !strings.Contains(narrow, "Enter:send") {
		t.Fatalf("narrow bar dropped pinned Enter:send: %q", narrow)
	}
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 24})

	seedSession(h, "s2", "work-session", "/tmp", "working")
	h.m.SelectSession("s2")
	working := bottomBarLine(t, h, width)
	if !strings.Contains(working, "Ctrl+X:interrupt") || !strings.Contains(working, "Enter:steer") {
		t.Fatalf("working shortcuts bar missing interrupt/steer: %q", working)
	}
	if strings.Contains(working, "Enter:send") {
		t.Fatalf("working shortcuts bar must not offer plain Enter:send: %q", working)
	}

	// Esc unfocuses the prompt to scrollback; hints follow focus.
	h.key("esc")
	scrollback := bottomBarLine(t, h, width)
	for _, want := range []string{"↑/↓:scroll", "Esc:dashboard"} {
		if !strings.Contains(scrollback, want) {
			t.Fatalf("scrollback shortcuts bar missing %q: %q", want, scrollback)
		}
	}

	// Height < 8 hides the shortcuts bar and keeps the status line on the last row.
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 7})
	short := assertFullWidthClearedRows(t, rawScreen(h), width)
	last := ansi.Strip(short[len(short)-1])
	if !strings.Contains(last, "fake/model") || !strings.Contains(last, "[SIMPLE] wonderful-night") {
		t.Fatalf("status line not kept on short screen: %q", last)
	}
	if !strings.Contains(short[len(short)-1], backgroundRGB(theme.Dark().Bg)) {
		t.Fatalf("short screen status line lacks theme background: %q", short[len(short)-1])
	}
	for _, dead := range []string{"Enter:steer", "Esc:dashboard", "↑/↓:scroll"} {
		if strings.Contains(last, dead) {
			t.Fatalf("short screen still rendered shortcuts hint %q: %q", dead, last)
		}
	}
}

func TestAppDashboardAndHelpShortcutsBar(t *testing.T) {
	const width = 100
	h := setupShortcutsHarness(t, width, 24)

	dash := bottomBarLine(t, h, width)
	const wantDash = "↑/↓ select · Enter open · n new · / search · Tab peek · ? help"
	if !strings.Contains(dash, wantDash) || !strings.Contains(dash, "[SIMPLE] wonderful-night") {
		t.Fatalf("dashboard footer missing hints or theme tag: %q", dash)
	}

	// At 80 columns the shared footer drops unpinned hints but keeps ? help.
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	narrowDash := bottomBarLine(t, h, 80)
	if !strings.Contains(narrowDash, "? help") || !strings.Contains(narrowDash, "[SIMPLE] wonderful-night") {
		t.Fatalf("narrow dashboard footer lost ? help: %q", narrowDash)
	}
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 24})

	h.key("?")
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("help overlay did not open:\n%s", h.screen())
	}
	helpBar := bottomBarLine(t, h, width)
	if !strings.Contains(helpBar, "Esc:close") {
		t.Fatalf("help bar missing Esc: %q", helpBar)
	}
	h.key("esc")
	if !strings.Contains(bottomBarLine(t, h, width), "? help") {
		t.Fatalf("dashboard hints not restored after help: %q", bottomBarLine(t, h, width))
	}

	seedSession(h, "s1", "help-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.key("esc") // unfocus prompt to scrollback
	h.key("?")
	sessionHelpBar := bottomBarLine(t, h, width)
	if !strings.Contains(sessionHelpBar, "Esc:close") {
		t.Fatalf("session help bar missing Esc: %q", sessionHelpBar)
	}
	h.key("esc")
	if !strings.Contains(bottomBarLine(t, h, width), "Esc:dashboard") {
		t.Fatalf("session scrollback hints not restored after help: %q", bottomBarLine(t, h, width))
	}
}
