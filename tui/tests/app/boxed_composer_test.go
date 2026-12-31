package app_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func setupComposerHarness(t *testing.T, width, height int, noColor bool) *harness {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	if noColor {
		t.Setenv("NO_COLOR", "1")
	} else {
		t.Setenv("NO_COLOR", "")
	}
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	seedSession(h, "s1", "boxed-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	return h
}

func setupBoxedComposerHarness(t *testing.T, width, height int) *harness {
	return setupComposerHarness(t, width, height, false)
}

// composerBoxBounds returns the row indices of the composer's top and bottom
// rounded edges in a plain (ANSI-stripped) screen.
func composerBoxBounds(t *testing.T, lines []string) (int, int) {
	t.Helper()
	top, bottom := -1, -1
	for i, l := range lines {
		plain := ansi.Strip(l)
		if top < 0 && strings.Contains(plain, "╭") && strings.Contains(plain, "╮") {
			top = i
		}
		if top >= 0 && strings.Contains(plain, "╰") && strings.Contains(plain, "╯") {
			bottom = i
			break
		}
	}
	if top < 0 || bottom <= top {
		t.Fatalf("composer box not found:\n%s", strings.Join(lines, "\n"))
	}
	return top, bottom
}

func assertBoxedComposerRows(t *testing.T, lines []string, top, bottom, width int) {
	t.Helper()
	for i := top; i <= bottom; i++ {
		if w := textutil.Width(lines[i]); w != width {
			t.Fatalf("composer row %d width = %d, want %d", i, w, width)
		}
	}
	for i := top + 1; i < bottom; i++ {
		plain := strings.TrimSpace(ansi.Strip(lines[i]))
		if !strings.HasPrefix(plain, "│") || !strings.HasSuffix(plain, "│") {
			t.Fatalf("composer body row %d lacks side borders: %q", i, plain)
		}
	}
}

func TestAppComposerIsBoxed(t *testing.T) {
	const width = 80
	h := setupBoxedComposerHarness(t, width, 24)
	lines := assertFullWidthClearedRows(t, rawScreen(h), width)
	top, bottom := composerBoxBounds(t, lines)
	assertBoxedComposerRows(t, lines, top, bottom, width)
	if bottom-top < 2 {
		t.Fatalf("composer box too short: top=%d bottom=%d", top, bottom)
	}

	accent := colorFG(theme.Terminal().Accent)
	border := colorFG(theme.Terminal().Border)
	if !strings.Contains(lines[top], accent) || !strings.Contains(lines[bottom], accent) {
		t.Fatalf("focused composer border should use accent:\n%s\n%s", lines[top], lines[bottom])
	}
	h.key("esc") // unfocus prompt -> scrollback
	lines = assertFullWidthClearedRows(t, rawScreen(h), width)
	top, bottom = composerBoxBounds(t, lines)
	assertBoxedComposerRows(t, lines, top, bottom, width)
	if !strings.Contains(lines[top], border) || !strings.Contains(lines[bottom], border) {
		t.Fatalf("unfocused composer border should use border slot:\n%s\n%s", lines[top], lines[bottom])
	}

	// Too-short height falls back to the plain single-line divider composer.
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 5})
	short := assertFullWidthClearedRows(t, rawScreen(h), width)
	for _, l := range short {
		plain := ansi.Strip(l)
		if strings.Contains(plain, "╭") || strings.Contains(plain, "╰") {
			t.Fatalf("short composer should fall back to plain divider: %q", plain)
		}
	}
	if !strings.Contains(ansi.Strip(short[len(short)-1]), "[SIMPLE]") {
		t.Fatalf("short screen lost status line:\n%s", strings.Join(short, "\n"))
	}

	// Mono theme still draws the rounded box with no ANSI colour escapes.
	hMono := setupComposerHarness(t, width, 24, true)
	rawMono := rawScreen(hMono)
	mono := assertFullWidthClearedRows(t, rawMono, width)
	top, bottom = composerBoxBounds(t, mono)
	assertBoxedComposerRows(t, mono, top, bottom, width)
	if strings.Contains(rawMono, "\x1b[") {
		t.Fatalf("mono theme emitted ANSI escapes")
	}
}

func TestAppComposerShowsModelOnBottomEdge(t *testing.T) {
	const width = 80
	h := setupBoxedComposerHarness(t, width, 24)
	lines := assertFullWidthClearedRows(t, rawScreen(h), width)
	_, bottom := composerBoxBounds(t, lines)
	if !strings.Contains(ansi.Strip(lines[bottom]), "fake/model") {
		t.Fatalf("bottom edge missing current model: %q", ansi.Strip(lines[bottom]))
	}

	row := map[string]any{
		"sessionId": "s1", "title": "boxed-session", "cwd": "/tmp",
		"activity": "idle", "modelId": "anthropic/claude-sonnet-4-5",
		"lastChangeUnixMs": h.clock.UnixMilli(),
	}
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	lines = assertFullWidthClearedRows(t, rawScreen(h), width)
	_, bottom = composerBoxBounds(t, lines)
	if !strings.Contains(ansi.Strip(lines[bottom]), "anthropic/claude-sonnet-4-5") {
		t.Fatalf("bottom edge did not follow model change: %q", ansi.Strip(lines[bottom]))
	}

	row["modelId"] = ""
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	lines = assertFullWidthClearedRows(t, rawScreen(h), width)
	_, bottom = composerBoxBounds(t, lines)
	if !strings.Contains(ansi.Strip(lines[bottom]), "wonderful") {
		t.Fatalf("bottom edge missing wonderful fallback: %q", ansi.Strip(lines[bottom]))
	}
}

func TestAppComposerKeepsFourLineGrowth(t *testing.T) {
	const width = 80
	const height = 24
	h := setupBoxedComposerHarness(t, width, height)

	boxHeight := func() int {
		t.Helper()
		lines := assertFullWidthClearedRows(t, rawScreen(h), width)
		top, bottom := composerBoxBounds(t, lines)
		assertBoxedComposerRows(t, lines, top, bottom, width)
		if bar := ansi.Strip(lines[len(lines)-1]); !strings.Contains(bar, "Enter:send") {
			t.Fatalf("0849 shortcuts bar lost: %q", bar)
		}
		if status := ansi.Strip(lines[len(lines)-2]); !strings.Contains(status, "fake/model") {
			t.Fatalf("status line lost: %q", status)
		}
		return bottom - top + 1
	}

	h.runes("line1")
	if got := boxHeight(); got != 3 {
		t.Fatalf("1-line draft box height = %d, want 3", got)
	}
	for n := 2; n <= 4; n++ {
		keyPress(h, altEnter())
		h.runes(fmt.Sprintf("line%d", n))
		if got := boxHeight(); got != n+2 {
			t.Fatalf("%d-line draft box height = %d, want %d", n, got, n+2)
		}
	}
	keyPress(h, altEnter())
	h.runes("line5")
	if got := boxHeight(); got != 6 {
		t.Fatalf("5-line draft box height = %d, want 6 (capped at 4 content lines)", got)
	}
}
