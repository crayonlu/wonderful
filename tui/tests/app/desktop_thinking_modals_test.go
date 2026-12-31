package app_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func modalCardWidth(screen string) int {
	for _, line := range strings.Split(screen, "\n") {
		plain := ansi.Strip(line)
		if i := strings.Index(plain, "╭"); i >= 0 {
			if j := strings.LastIndex(plain, "╮"); j > i {
				return textutil.Width(plain[i : j+len("╮")])
			}
		}
	}
	return 0
}

func TestModalWidthGrowsOnDesktop(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))

	measure := func(width, height int) int {
		h := newHarness(t, nil)
		h.ready()
		h.m.Update(tea.WindowSizeMsg{Width: width, Height: height})
		seedSession(h, "s1", "modal-session", "/tmp", "idle")
		h.m.SelectSession("s1")
		h.key("?")
		return modalCardWidth(h.screen())
	}
	if got := measure(215, 59); got < 96 || got > 104 {
		t.Fatalf("desktop help card width = %d, want 96..104", got)
	}
	if got := measure(80, 24); got <= 0 || got > 76 {
		t.Fatalf("80-col help card width = %d, want 1..76", got)
	}
	if got := measure(40, 20); got <= 0 || got > 36 {
		t.Fatalf("40-col help card width = %d, want 1..36", got)
	}

	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	seedSession(h, "s1", "help-balance", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.key("?")
	screen := h.screen()
	plain := ansi.Strip(screen)
	if !strings.Contains(plain, "Dashboard") || !strings.Contains(plain, "Session & Scrollback") {
		t.Fatalf("desktop help missing two-column sections:\n%s", plain)
	}
	sameRow := false
	for _, line := range strings.Split(plain, "\n") {
		if strings.Contains(line, "Dashboard") && strings.Contains(line, "Session & Scrollback") {
			sameRow = true
			break
		}
	}
	if !sameRow {
		t.Fatalf("desktop help is not a balanced 2-column layout:\n%s", plain)
	}
	helpBottom, composerTop := -1, -1
	seenHelp := false
	for i, line := range strings.Split(plain, "\n") {
		if strings.Contains(line, "Keybindings") {
			seenHelp = true
		}
		if seenHelp && helpBottom < 0 && strings.Contains(line, "╰") {
			helpBottom = i
			continue
		}
		if helpBottom >= 0 && strings.Contains(line, "╭") {
			composerTop = i
			break
		}
	}
	if helpBottom < 0 || composerTop < 0 || helpBottom >= composerTop {
		t.Fatalf("help modal overlaps composer: helpBottom=%d composerTop=%d\n%s", helpBottom, composerTop, plain)
	}
}

func TestUserLinePaintsFullWidthBand(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	const width = 215
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 59})
	seedSession(h, "s1", "band-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content":       map[string]any{"type": "text", "text": "paint this prompt"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	raw := h.m.View().Content
	var band string
	for _, line := range strings.Split(raw, "\n") {
		if strings.Contains(ansi.Strip(line), "paint this prompt") {
			band = line
			break
		}
	}
	if band == "" {
		t.Fatalf("user prompt missing:\n%s", ansi.Strip(raw))
	}
	if w := textutil.Width(band); w != width {
		t.Fatalf("user band width = %d, want %d", w, width)
	}
	if !strings.Contains(ansi.Strip(band), "▎ ") {
		t.Fatalf("user band lacks accent gutter:\n%q", band)
	}
}
