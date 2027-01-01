package app_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/textutil"
)

func textDisplayCol(t *testing.T, screen, rowSub, needle string) int {
	t.Helper()
	for _, l := range strings.Split(screen, "\n") {
		if strings.Contains(l, rowSub) {
			before, _, ok := strings.Cut(l, needle)
			if !ok {
				t.Fatalf("row %q missing %q", l, needle)
			}
			return textutil.Width(before)
		}
	}
	t.Fatalf("screen missing row containing %q:\n%s", rowSub, screen)
	return -1
}

// Placeholder text must sit at the exact same screen column when the composer
// gains or loses focus; only the caret glyph toggles inside its reserved slot.
func TestPlaceholderPositionStableAcrossFocus(t *testing.T) {
	h2 := newHarness(t, nil)
	h2.ready()
	seedSession(h2, "s1", "focus-align", "/tmp", "idle")
	composerRow := findRow(h2.screen(), "Start a task…")
	clickAt(h2, 10, composerRow) // click into dashboard composer to focus it
	before := h2.screen()
	if !strings.Contains(before, "▏Start a task…") {
		t.Fatalf("expected focused dashboard placeholder with caret:\n%s", before)
	}
	dashFocusedCol := textDisplayCol(t, before, "Start a task…", "Start a task…")

	h2.key("esc") // unfocus dashboard dispatch composer -> ZoneList
	after := h2.screen()
	dashUnfocusedCol := textDisplayCol(t, after, "Start a task…", "Start a task…")
	if dashFocusedCol != dashUnfocusedCol {
		t.Fatalf("Start a task placeholder shifted on blur: focused col %d, unfocused col %d\nfocused:\n%s\nunfocused:\n%s",
			dashFocusedCol, dashUnfocusedCol, before, after)
	}

	// Session composer: focused Ask wonderful… -> Esc unfocuses prompt.
	h3 := newHarness(t, nil)
	h3.ready()
	seedSession(h3, "s1", "focus-align", "/tmp", "idle")
	h3.m.SelectSession("s1")
	sessBefore := h3.screen()
	fCol := textDisplayCol(t, sessBefore, "Ask wonderful…", "Ask wonderful…")
	h3.key("esc")
	sessAfter := h3.screen()
	uCol := textDisplayCol(t, sessAfter, "Type to reply…", "Type to reply…")
	if fCol != uCol {
		t.Fatalf("session placeholder shifted on blur: focused col %d, unfocused col %d\nfocused:\n%s\nunfocused:\n%s",
			fCol, uCol, sessBefore, sessAfter)
	}
}
