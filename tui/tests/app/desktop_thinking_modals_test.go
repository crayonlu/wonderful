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
	if got := measure(215, 59); got <= 84 || got > 140 {
		t.Fatalf("desktop help card width = %d, want 85..140", got)
	}
	if got := measure(80, 24); got <= 0 || got > 76 {
		t.Fatalf("80-col help card width = %d, want 1..76", got)
	}
	if got := measure(40, 20); got <= 0 || got > 36 {
		t.Fatalf("40-col help card width = %d, want 1..36", got)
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
	if !strings.Contains(band, "48;2;") && !strings.Contains(band, "48;5;") {
		t.Fatalf("user band lacks theme background:\n%q", band)
	}
}
