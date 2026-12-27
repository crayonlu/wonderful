package app_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/theme"
)

func TestStatusLineShowsRealContextAlarmAndGitBranch(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "")
	h := newHarness(t, nil)
	h.writeConfig(`[ui]
status_line = ["model", "context", "git"]
`)
	h.rebuild()
	h.ready()

	row := map[string]any{
		"sessionId": "s1", "title": "ctx-session", "cwd": "/tmp",
		"activity": "idle", "modelId": "fake/model",
		"contextPercent": 42, "gitBranch": "feature/main",
		"lastChangeUnixMs": h.clock.UnixMilli(),
	}
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	h.m.SelectSession("s1")
	screen := h.screen()
	for _, want := range []string{"42% ctx", "git:feature/main"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("status line missing %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "0% ctx") {
		t.Fatalf("0%% placeholder leaked into status line:\n%s", screen)
	}

	// Crossing the 80% watermark must highlight the context item in bold NeedsInput.
	row["contextPercent"] = 85
	row["gitBranch"] = "feature/wip"
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	plain := h.screen()
	raw := rawScreen(h)
	if !strings.Contains(plain, "85% ctx") || !strings.Contains(plain, "git:feature/wip") {
		t.Fatalf("updated status line missing alarm/git values:\n%s", plain)
	}
	idx := strings.Index(raw, "85% ctx")
	if idx < 0 {
		t.Fatalf("raw screen missing 85%% ctx:\n%s", raw)
	}
	start := idx - 48
	if start < 0 {
		start = 0
	}
	prefix := raw[start:idx]
	ansi := strings.LastIndex(prefix, "\x1b[")
	if ansi < 0 {
		t.Fatalf("no ANSI sequence before 85%% ctx: %q", prefix)
	}
	seq := prefix[ansi:]
	needs := colorRGB(theme.Dark().NeedsInput)
	if !strings.Contains(seq, needs) || !(strings.Contains(seq, "\x1b[1m") || strings.Contains(seq, "1;38;2;")) {
		t.Fatalf("context alarm not bold NeedsInput (%s): SGR %q", needs, seq)
	}
}
