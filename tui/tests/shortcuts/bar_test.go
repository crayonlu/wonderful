package shortcuts_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/shortcuts"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func TestShortcutsBarTruncatesUnpinnedFirst(t *testing.T) {
	hints := []shortcuts.Hint{
		{Keys: "Enter", Label: "send", Pinned: true},
		{Keys: "Alt+Enter", Label: "newline"},
		{Keys: "Tab", Label: "scrollback"},
		{Keys: "/", Label: "commands"},
		{Keys: "?", Label: "help", Pinned: true},
	}

	bar := shortcuts.Bar(hints, 20)
	if w := textutil.Width(bar); w > 20 {
		t.Fatalf("Bar width = %d, want <= 20: %q", w, bar)
	}
	for _, want := range []string{"Enter:send", "?:help"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("pinned hint %q missing from narrow bar %q", want, bar)
		}
	}
	for _, dropped := range []string{"Alt+Enter:newline", "Tab:scrollback", "/:commands"} {
		if strings.Contains(bar, dropped) {
			t.Fatalf("unpinned hint %q should be dropped first: %q", dropped, bar)
		}
	}

	// At intermediate width, hints are dropped from the right, preserving order.
	mid := shortcuts.Bar(hints, 45)
	if w := textutil.Width(mid); w > 45 {
		t.Fatalf("Bar width = %d, want <= 45: %q", w, mid)
	}
	if !strings.Contains(mid, "Alt+Enter:newline") || strings.Contains(mid, "/:commands") {
		t.Fatalf("unpinned hints not dropped right-to-left: %q", mid)
	}

	// Even when pinned hints alone exceed width, the hard cap holds with no
	// partial wide glyphs.
	tiny := shortcuts.Bar([]shortcuts.Hint{{Keys: "↑/↓", Label: "select", Pinned: true}}, 4)
	if w := textutil.Width(tiny); w > 4 {
		t.Fatalf("tiny Bar width = %d, want <= 4: %q", w, tiny)
	}
	if got := shortcuts.Bar(hints, 0); got != "" {
		t.Fatalf("Bar width 0 = %q, want empty", got)
	}
}

func TestShortcutsSessionHintsByState(t *testing.T) {
	idle := shortcuts.Bar(shortcuts.SessionHints(true, false, false, false), 80)
	for _, want := range []string{"Enter:send", "Alt+Enter:newline", "Tab:scrollback", "/:commands", "?:help"} {
		if !strings.Contains(idle, want) {
			t.Fatalf("idle prompt hints missing %q: %q", want, idle)
		}
	}

	working := shortcuts.Bar(shortcuts.SessionHints(true, true, false, false), 80)
	if !strings.Contains(working, "Ctrl+X:interrupt") || !strings.Contains(working, "Enter:steer") {
		t.Fatalf("working hints missing steer/interrupt: %q", working)
	}
	if strings.Contains(working, "Enter:send") {
		t.Fatalf("working hints must not offer plain Enter:send: %q", working)
	}
	if w := textutil.Width(shortcuts.Bar(shortcuts.SessionHints(true, true, false, false), 20)); w > 20 {
		t.Fatalf("narrow working bar width = %d, want <= 20", w)
	} else if !strings.Contains(shortcuts.Bar(shortcuts.SessionHints(true, true, false, false), 20), "Ctrl+X:interrupt") {
		t.Fatalf("narrow working bar lost pinned interrupt")
	}

	scrollback := shortcuts.Bar(shortcuts.SessionHints(false, false, false, false), 80)
	for _, want := range []string{"↑/↓:scroll", "Shift+↑/↓:turn", "Space:type", "Tab:prompt", "Esc:dashboard", "?:help"} {
		if !strings.Contains(scrollback, want) {
			t.Fatalf("scrollback hints missing %q: %q", want, scrollback)
		}
	}
	vim := shortcuts.Bar(shortcuts.SessionHints(false, false, false, true), 80)
	if !strings.Contains(vim, "j/k:scroll") {
		t.Fatalf("vim scrollback hints missing j/k:scroll: %q", vim)
	}

	child := shortcuts.Bar(shortcuts.SessionHints(false, false, true, false), 80)
	if !strings.Contains(child, "Esc:parent") || !strings.Contains(child, "Ctrl+X:cancel") {
		t.Fatalf("child hints missing parent/cancel: %q", child)
	}
}

func TestShortcutsDashboardAndOverlayHints(t *testing.T) {
	const want = "↑/↓ select · Enter open · n new · / search · Tab peek · ? help"
	if got := shortcuts.Bar(shortcuts.DashboardHints(), 80); got != want {
		t.Fatalf("DashboardHints bar = %q, want %q", got, want)
	}
	if !strings.Contains(shortcuts.Bar(shortcuts.HelpHints(), 80), "Esc:close") {
		t.Fatalf("HelpHints missing Esc:close")
	}
	for _, want := range []string{"↑/↓:select", "Enter:apply", "Esc:close"} {
		if got := shortcuts.Bar(shortcuts.PickerHints(), 80); !strings.Contains(got, want) {
			t.Fatalf("PickerHints missing %q: %q", want, got)
		}
	}
}
