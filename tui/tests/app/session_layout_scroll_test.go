package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/client"
)

func TestSessionLayoutScrollShortOverflowScrollableByWheelAndPageKeys(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	// At 100x24: header (3) + gap (1) + boxed composer (3) + footer (1) = 8 chrome rows,
	// leaving a 16-row transcript viewport. seedTranscript(19) produces 20 lines
	// (19 numbered lines + trailing newline), a 4-line overflow that was completely
	// unscrollable under the old height-3=21 math.
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	seedSession(h, "s1", "short-overflow", "/tmp", "idle")
	seedTranscript(h, "s1", 19)
	h.m.SelectSession("s1")

	screen := h.screen()
	if !strings.Contains(screen, "scroll-line-019") || strings.Contains(screen, "scroll-line-001") {
		t.Fatalf("expected 4-line overflow at tail (019 visible, 001 hidden):\n%s", screen)
	}

	wheelUp := tea.MouseWheelMsg{Button: tea.MouseWheelUp}
	wheelDown := tea.MouseWheelMsg{Button: tea.MouseWheelDown}

	// Wheel up 1 notch (-3 lines) from maxTop=4 lands at scrollTop=1.
	h.m.Update(wheelUp)
	if h.m.FollowTail() || h.m.ScrollTop() != 1 {
		t.Fatalf("after 1st wheelUp: followTail=%v scrollTop=%d, want false, 1", h.m.FollowTail(), h.m.ScrollTop())
	}
	screen = h.screen()
	if !strings.Contains(screen, "↑ Scrolled · End to follow") || !strings.Contains(screen, "scroll-line-002") || strings.Contains(screen, "scroll-line-019") {
		t.Fatalf("1st wheelUp did not scroll 3 lines up from tail:\n%s", screen)
	}

	// Wheel up again reaches top (scrollTop=0) showing line 001.
	h.m.Update(wheelUp)
	if h.m.ScrollTop() != 0 {
		t.Fatalf("after 2nd wheelUp: scrollTop=%d, want 0", h.m.ScrollTop())
	}
	if !strings.Contains(h.screen(), "scroll-line-001") {
		t.Fatalf("2nd wheelUp did not reach scroll-line-001:\n%s", h.screen())
	}

	// Wheel down 1 notch (+3 lines) lands at scrollTop=3 (still 1 line above maxTop=4).
	h.m.Update(wheelDown)
	if h.m.FollowTail() || h.m.ScrollTop() != 3 {
		t.Fatalf("after 1st wheelDown: followTail=%v scrollTop=%d, want false, 3", h.m.FollowTail(), h.m.ScrollTop())
	}

	// Wheel down again hits maxTop=4 and re-attaches followTail.
	h.m.Update(wheelDown)
	if !h.m.FollowTail() || h.m.ScrollTop() != 4 {
		t.Fatalf("after 2nd wheelDown: followTail=%v scrollTop=%d, want true, 4", h.m.FollowTail(), h.m.ScrollTop())
	}

	// PgUp / PgDn also scroll this 4-line overflow cleanly.
	h.key("pgup")
	if h.m.FollowTail() || h.m.ScrollTop() != 0 {
		t.Fatalf("PgUp on 4-line overflow: followTail=%v scrollTop=%d, want false, 0", h.m.FollowTail(), h.m.ScrollTop())
	}
	if screen := h.screen(); !strings.Contains(screen, "scroll-line-001") || strings.Contains(screen, "scroll-line-019") {
		t.Fatalf("PgUp did not reveal top of 4-line overflow:\n%s", screen)
	}
	h.key("pgdown")
	if !h.m.FollowTail() || h.m.ScrollTop() != 4 {
		t.Fatalf("PgDown on 4-line overflow: followTail=%v scrollTop=%d, want true, 4", h.m.FollowTail(), h.m.ScrollTop())
	}

	// Dynamic chrome shrinkage: working + search reduce viewport by 2 rows (body=14),
	// so seedTranscript(17) (18 lines) overflows by 4 lines and is scrollable too.
	h2 := newHarness(t, nil)
	h2.ready()
	h2.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	seedSession(h2, "s2", "dynamic-overflow", "/tmp", "working")
	seedTranscript(h2, "s2", 17)
	h2.m.SelectSession("s2")
	keyPress(h2, ctrlRune('f'))
	h2.m.Update(wheelUp)
	if h2.m.FollowTail() || h2.m.ScrollTop() != 1 {
		t.Fatalf("dynamic chrome wheelUp: followTail=%v scrollTop=%d, want false, 1", h2.m.FollowTail(), h2.m.ScrollTop())
	}
}

func TestSessionLayoutScrollFollowUpDeduplicated(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "queue-dedup", "/tmp", "working")
	h.m.SelectSession("s1")

	h.runes("first queued task")
	keyPress(h, ctrlRune('j'))
	screen := h.screen()
	if !strings.Contains(screen, "↳ 1. first queued task") {
		t.Fatalf("expected queue line for first task:\n%s", screen)
	}
	if strings.Contains(screen, "↳ queued follow-up") {
		t.Fatalf("redundant follow-up badge rendered alongside queue list:\n%s", screen)
	}
	if got := strings.Count(screen, "first queued task"); got != 1 {
		t.Fatalf("first queued task rendered %d times, want 1:\n%s", got, screen)
	}

	h.runes("second queued task")
	keyPress(h, ctrlRune('j'))
	screen = h.screen()
	if !strings.Contains(screen, "↳ 1. first queued task") || !strings.Contains(screen, "↳ 2. second queued task") {
		t.Fatalf("expected both queue items:\n%s", screen)
	}
	if strings.Contains(screen, "↳ queued follow-up") {
		t.Fatalf("redundant follow-up badge rendered alongside 2-item queue:\n%s", screen)
	}
	if got := strings.Count(screen, "second queued task"); got != 1 {
		t.Fatalf("second queued task rendered %d times, want 1:\n%s", got, screen)
	}

	// Compact terminal height (< 14) collapses to the single-line badge without
	// also rendering the numbered queue list.
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	compact := h.screen()
	if !strings.Contains(compact, "↳ queued follow-up (2): second queued task") {
		t.Fatalf("compact height missing collapsed follow-up badge:\n%s", compact)
	}
	if strings.Contains(compact, "↳ 1. first queued task") {
		t.Fatalf("compact height rendered queue list alongside collapsed badge:\n%s", compact)
	}
}

func TestSessionLayoutScrollOverlayErrorsPreservesFindAndWorking(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	seedSession(h, "s1", "overlay-session", "/tmp", "working")
	notifyText(h, "s1", "ERROR_ALPHA line\nordinary line\n", 1)
	h.m.SelectSession("s1")

	// Queue a follow-up, open Find: search bar, and inject an error banner.
	h.runes("queued item")
	keyPress(h, ctrlRune('j'))
	keyPress(h, ctrlRune('f'))
	h.runes("error_")

	h.m.RunCmd(h.m.ApplyInbound(client.Inbound{
		Kind: client.InboundResponseErr,
		Err: &client.Error{
			Code:    -32000,
			Message: "upstream boom",
			Data:    client.ErrorData{Code: "WF9001"},
		},
	}))

	screen := h.screen()
	lines := strings.Split(screen, "\n")
	if len(lines) != 24 {
		t.Fatalf("screen line count = %d, want 24", len(lines))
	}
	rowOf := func(sub string) int {
		for i, l := range lines {
			if strings.Contains(l, sub) {
				return i
			}
		}
		return -1
	}
	errRow := rowOf("! error: WF9001: upstream boom")
	workRow := rowOf("Working ·")
	queueRow := rowOf("↳ 1. queued item")
	findRow := rowOf("Find: error_▏  1/1")
	if errRow < 0 || workRow < 0 || queueRow < 0 || findRow < 0 {
		t.Fatalf("missing strip (err=%d work=%d queue=%d find=%d):\n%s", errRow, workRow, queueRow, findRow, screen)
	}
	if !(errRow < workRow && workRow < queueRow && queueRow < findRow) {
		t.Fatalf("expected error(%d) < working(%d) < queue(%d) < find(%d):\n%s", errRow, workRow, queueRow, findRow, screen)
	}

	// Close search and trigger a notice alongside the error while still working:
	// both error and notice must sit above the Working strip without clobbering it.
	h.key("esc")
	keyPress(h, ctrlRune('x'))
	screen = h.screen()
	lines = strings.Split(screen, "\n")
	errRow = rowOf("! error: WF9001: upstream boom")
	noticeRow := rowOf("! Interrupting turn…")
	workRow = rowOf("Working ·")
	queueRow = rowOf("↳ 1. queued item")
	if errRow < 0 || noticeRow < 0 || workRow < 0 || queueRow < 0 {
		t.Fatalf("missing notice/error/working strip (err=%d notice=%d work=%d queue=%d):\n%s", errRow, noticeRow, workRow, queueRow, screen)
	}
	if !(errRow < noticeRow && noticeRow < workRow && workRow < queueRow) {
		t.Fatalf("expected error(%d) < notice(%d) < working(%d) < queue(%d):\n%s", errRow, noticeRow, workRow, queueRow, screen)
	}
}

func TestSessionLayoutScrollWideFencedCodeWrapsBeforeGutter(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")

	cases := []struct {
		name   string
		width  int
		height int
		pad    int
		canvas int
	}{
		{name: "narrow50", width: 50, height: 24, pad: 1, canvas: 48},
		{name: "standard80", width: 80, height: 24, pad: 1, canvas: 78},
		{name: "ultrawide160", width: 160, height: 24, pad: 16, canvas: 128},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			h.m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			seedSession(h, "s1", "code-wrap", "/tmp", "idle")
			h.m.SelectSession("s1")

			// Exact-canvas-width code line ending in "XY": prepending "│ " (2 cells)
			// without wrapping to canvas-2 first would overflow canvas and truncate "XY".
			exactLine := strings.Repeat("a", tc.canvas-2) + "XY"
			extraWide := strings.Repeat("z", tc.canvas+30)
			seedAgentText(h, "s1", 1, "```go\n"+exactLine+"\n"+extraWide+"\n```")

			raw := h.m.View().Content
			rawLines := strings.Split(raw, "\n")
			if len(rawLines) != tc.height {
				t.Fatalf("row count = %d, want %d", len(rawLines), tc.height)
			}

			foundWrappedTail := false
			gutterLines := 0
			for i, rl := range rawLines {
				if w := ansi.StringWidth(rl); w > tc.width {
					t.Fatalf("row %d width = %d > terminal width %d: %q", i, w, tc.width, ansi.Strip(rl))
				}
				plain := ansi.Strip(rl)
				trimmedRight := strings.TrimRight(plain, " ")
				if strings.Contains(trimmedRight, "│ ") && strings.TrimSpace(trimmedRight) != "│" {
					// Composer border rows start with "│" on both sides; code lines have "│ " gutter only on left.
					if strings.HasSuffix(trimmedRight, "│") {
						continue
					}
					gutterLines++
					if w := ansi.StringWidth(trimmedRight); w > tc.pad+tc.canvas {
						t.Fatalf("code row %d overflowed canvas (width=%d > pad+canvas=%d): %q", i, w, tc.pad+tc.canvas, trimmedRight)
					}
					if strings.TrimSpace(trimmedRight) == "│ XY" {
						foundWrappedTail = true
					}
				}
			}
			if gutterLines < 3 {
				t.Fatalf("expected wrapped guttered code lines (>=3), got %d:\n%s", gutterLines, ansi.Strip(raw))
			}
			if !foundWrappedTail {
				t.Fatalf("expected exact-canvas code line tail '│ XY' wrapped onto next gutter line:\n%s", ansi.Strip(raw))
			}
		})
	}
}
