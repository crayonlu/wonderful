package app_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/theme"
)

func TestUXThemeColoringAndMono(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "color-session", "/tmp", "needs_input")

	th := theme.Terminal()
	styled := rawScreen(h)
	if !strings.Contains(styled, "\x1b[") {
		t.Fatalf("terminal dashboard emitted no ANSI styling")
	}
	if !strings.Contains(styled, colorFG(th.Accent)) {
		t.Fatalf("accent colour %s not found in themed dashboard", th.Accent)
	}
	if !strings.Contains(styled, colorFG(th.NeedsInput)) {
		t.Fatalf("needs_input colour %s not found in themed dashboard", th.NeedsInput)
	}
	h.m.SelectSession("s1")
	if !strings.Contains(rawScreen(h), colorFG(th.Accent)) {
		t.Fatalf("themed session header missing accent")
	}

	// Mono theme must produce completely plain text with zero ANSI escapes.
	t.Setenv("NO_COLOR", "1")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "mono.toml"))
	h.rebuild()
	h.ready()
	seedSession(h, "s2", "mono-session", "/tmp", "needs_input")
	for _, view := range []string{"dashboard", "session"} {
		if view == "session" {
			h.m.SelectSession("s2")
		}
		raw := rawScreen(h)
		// Mono must stay free of SGR colour escapes. Full-width rows, not CSI
		// erase sequences, are what clear a previous frame on a real terminal.
		plain := raw
		if strings.Contains(plain, "\x1b") {
			preview := raw
			if len(preview) > 200 {
				preview = preview[:200]
			}
			t.Fatalf("Mono %s view emitted ANSI escapes: %q", view, preview)
		}
		if !strings.Contains(raw, "◆ wonderful") {
			t.Fatalf("Mono %s view missing header", view)
		}
	}
	h.key("?")
	monoHelp := rawScreen(h)
	if strings.Contains(monoHelp, "\x1b") {
		t.Fatalf("Mono help modal emitted ANSI escapes")
	}
}

func TestUXMarkdownAndDiffStyling(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "markdown-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	markdown := "# Heading One\n## Heading Two\n```go\nfmt.Println(\"hi\")\n```\nUse `code` and **bold**\n- list item\n[image: shot.png]"
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": markdown},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	raw := rawScreen(h)
	plain := ansi.Strip(raw)
	for _, want := range []string{"Heading One", "Heading Two", "│ fmt.Println", "Use code and bold", "- list item", "[image: shot.png]"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("markdown text missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "**") || strings.Contains(plain, "Use `code`") {
		t.Fatalf("markdown markers leaked:\n%s", plain)
	}
	th := theme.Terminal()
	if !strings.Contains(raw, colorFG(th.Accent)) {
		t.Fatalf("markdown styling missing accent colour %s", th.Accent)
	}
	if !strings.Contains(raw, "\x1b[2m") && !strings.Contains(raw, ";2m") {
		t.Fatalf("markdown styling missing dim/faint muted SGR")
	}
	// Diff styling under expanded tool card.
	h.key("esc")
	h.key("enter")
	if !strings.Contains(h.screen(), "│ ") {
		t.Fatalf("muted gutter missing in styled session")
	}
}

func TestUXWorkingSpinnerAndScrolledBadge(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "working-session", "/tmp", "working")
	h.m.SelectSession("s1")

	screen := h.screen()
	if !strings.Contains(screen, "Working ·") {
		t.Fatalf("live working indicator missing:\n%s", screen)
	}
	if strings.Contains(screen, "Ctrl+X interrupt") {
		t.Fatalf("live working indicator still repeats interrupt hint:\n%s", screen)
	}
	if cmd := h.m.Init(); cmd == nil {
		t.Fatal("Init returned no commands for working session")
	} else if b, ok := cmd().(tea.BatchMsg); !ok || len(b) != 3 {
		t.Fatal("demand-driven tick command not added for working session")
	}
	th := theme.Terminal()
	if !strings.Contains(rawScreen(h), colorFG(th.Working)) {
		t.Fatalf("working indicator not themed with Working colour")
	}

	// Scroll up in scrollback to detach from tail -> header pill appears.
	seedTranscript(h, "s1", 60)
	h.key("esc")
	for range 5 {
		h.key("up")
	}
	if !strings.Contains(h.screen(), "↑ Scrolled · End to follow") {
		t.Fatalf("detached scrollback badge missing:\n%s", h.screen())
	}

	// Idle roster must not require a tick.
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{map[string]any{
		"sessionId": "s1", "title": "working-session", "cwd": "/tmp",
		"activity": "idle", "modelId": "fake/model",
	}}})
	if b, ok := h.m.Init()().(tea.BatchMsg); !ok || len(b) != 2 {
		t.Fatal("Init still scheduled a tick for an idle roster")
	}
}
