package app_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func TestBottomChromeHasNoDuplicationAndBalancesLeftRight(t *testing.T) {
	sizes := []struct{ w, h int }{
		{40, 20}, {80, 24}, {120, 36}, {215, 59},
	}
	for _, sz := range sizes {
		t.Run(fmt.Sprintf("%dx%d", sz.w, sz.h), func(t *testing.T) {
			t.Setenv("TERM", "xterm-256color")
			t.Setenv("COLORTERM", "truecolor")
			t.Setenv("FORCE_COLOR", "")
			t.Setenv("NO_COLOR", "")
			t.Setenv("WF_THEME", "wonderful-night")
			t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))

			h := newHarness(t, nil)
			h.ready()
			h.m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})

			dash := assertFullWidthClearedRows(t, rawScreen(h), sz.w)
			assertFooterFits(t, dash, sz.w)
			dashPlain := joinPlain(dash)
			if strings.Contains(dashPlain, "[n] New") {
				t.Fatalf("dashboard still shows duplicate top shortcut strip:\n%s", dashPlain)
			}
			if strings.Count(dashPlain, "n new") > 1 {
				t.Fatalf("dashboard repeated new-session hint:\n%s", dashPlain)
			}

			seedSession(h, "s1", "balance-session", "/tmp", "idle")
			h.m.SelectSession("s1")
			lines := assertFullWidthClearedRows(t, rawScreen(h), sz.w)
			assertFooterFits(t, lines, sz.w)

			bottom := lines
			if len(bottom) > 5 {
				bottom = bottom[len(bottom)-5:]
			}
			modelHits := 0
			for _, row := range bottom {
				modelHits += strings.Count(ansi.Strip(row), "fake/model")
			}
			if modelHits > 1 {
				t.Fatalf("model name appeared %d times in bottom 5 rows:\n%s", modelHits, joinPlain(bottom))
			}

			placeholder := composerPlaceholder(t, lines)
			if cols := textutil.Width(placeholder); cols > 36 {
				t.Fatalf("composer placeholder is %d cols, want <= 36: %q", cols, placeholder)
			}
			footer := ansi.Strip(lines[len(lines)-1])
			for _, hint := range []string{"Enter send", "/ cmds", "? help", "Tab prompt", "Esc home"} {
				if strings.Contains(placeholder, hint) {
					t.Fatalf("placeholder repeats footer shortcut %q: %q / %q", hint, placeholder, footer)
				}
			}
			if strings.Contains(footer, "[SIMPLE]") {
				t.Fatalf("footer still shows noisy [SIMPLE]: %q", footer)
			}
			if !strings.Contains(footer, "fake/model") && sz.w >= 80 {
				t.Fatalf("session footer missing left model metadata: %q", footer)
			}
			if sz.w >= 80 && !strings.Contains(footer, "? help") && !strings.Contains(footer, "Enter send") {
				t.Fatalf("session footer missing right hints: %q", footer)
			}
		})
	}
}

func joinPlain(lines []string) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ansi.Strip(l)
	}
	return strings.Join(out, "\n")
}

func assertFooterFits(t *testing.T, lines []string, width int) {
	t.Helper()
	if len(lines) == 0 {
		t.Fatal("empty screen")
	}
	last := lines[len(lines)-1]
	if w := textutil.Width(last); w != width {
		t.Fatalf("footer width = %d, want %d: %q", w, width, ansi.Strip(last))
	}
	for i, l := range lines {
		if w := textutil.Width(l); w != width {
			t.Fatalf("row %d width = %d, want %d", i, w, width)
		}
	}
}

func composerPlaceholder(t *testing.T, lines []string) string {
	t.Helper()
	top, bottom := composerBoxBounds(t, lines)
	if bottom-top < 2 {
		t.Fatalf("composer box too short")
	}
	body := strings.TrimSpace(ansi.Strip(lines[top+1]))
	body = strings.TrimPrefix(body, "│")
	body = strings.TrimSuffix(body, "│")
	body = strings.TrimSpace(body)
	body = strings.TrimPrefix(body, "›")
	body = strings.TrimSpace(body)
	body = strings.TrimPrefix(body, "▏")
	return strings.TrimSpace(body)
}
