package e2e_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/crayonlu/wonderful/tui/pty"
	"github.com/crayonlu/wonderful/tui/textutil"
)

const (
	journeyWait     = 10 * time.Second
	journeyTurnWait = 20 * time.Second
)

// findText locates substr on the virtual PTY grid and returns 1-indexed
// terminal column and row of the first matching cell.
func findText(ui pty.Session, substr string) (col, row int, ok bool) {
	if substr == "" {
		return 0, 0, false
	}
	for y, cells := range ui.Grid() {
		line := string(cells)
		idx := strings.Index(line, substr)
		if idx < 0 {
			continue
		}
		return utf8.RuneCountInString(line[:idx]) + 1, y + 1, true
	}
	return 0, 0, false
}

func waitFindText(t *testing.T, ui pty.Session, substr string, timeout time.Duration) (col, row int) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if c, r, ok := findText(ui, substr); ok {
			return c, r
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout %v waiting to locate %q on PTY grid:\n%s", timeout, substr, ui.Screen())
	return 0, 0
}

// click sends a real SGR left-button press and release at 1-indexed col,row.
func click(ui pty.Session, col, row int) {
	_ = ui.Send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", col, row, col, row))
}

// clickText waits until substr is on screen, then SGR-clicks its first cell.
func clickText(t *testing.T, ui pty.Session, substr string) {
	t.Helper()
	col, row := waitFindText(t, ui, substr, journeyWait)
	click(ui, col, row)
}

// wheel sends a real SGR wheel-up (button 64) or wheel-down (button 65) event.
func wheel(ui pty.Session, col, row int, up bool) {
	btn := 65
	if up {
		btn = 64
	}
	_ = ui.Send(fmt.Sprintf("\x1b[<%d;%d;%dM", btn, col, row))
}

func wheelUntil(t *testing.T, ui pty.Session, col, row int, up bool, cond func() bool, timeout time.Duration, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		wheel(ui, col, row, up)
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("timeout %v waiting for %s:\n%s", timeout, desc, ui.Screen())
}

// assertLayoutInvariants checks that no rendered line exceeds width, the
// session model name is not stacked twice in the bottom chrome, and rounded
// borders stay paired.
func assertLayoutInvariants(t *testing.T, screen string, width int) {
	t.Helper()
	if strings.Contains(screen, "panic:") || strings.Contains(screen, "runtime error:") {
		t.Fatalf("TUI panicked at width %d:\n%s", width, screen)
	}
	lines := strings.Split(screen, "\n")
	for i, line := range lines {
		if w := textutil.Width(line); w > width {
			t.Fatalf("screen row %d display width = %d, want <= %d:\n%s", i, w, width, screen)
		}
	}
	open, closeTop := strings.Count(screen, "╭"), strings.Count(screen, "╮")
	botL, botR := strings.Count(screen, "╰"), strings.Count(screen, "╯")
	if open != closeTop || botL != botR {
		t.Fatalf("unpaired rounded borders ╭=%d ╮=%d ╰=%d ╯=%d:\n%s", open, closeTop, botL, botR, screen)
	}
	if open > 0 && botL == 0 {
		t.Fatalf("rounded top border without matching bottom border:\n%s", screen)
	}
	if botL > 0 && open == 0 {
		t.Fatalf("rounded bottom border without matching top border:\n%s", screen)
	}
	if !sessionChromeVisible(screen) || len(lines) == 0 {
		return
	}
	bottom := lines
	if len(bottom) > 5 {
		bottom = bottom[len(bottom)-5:]
	}
	model := footerModelName(lines[len(lines)-1])
	if model == "" {
		return
	}
	hits := 0
	for _, row := range bottom {
		hits += strings.Count(row, model)
	}
	if hits > 1 {
		t.Fatalf("model name %q appeared %d times in bottom 5 rows:\n%s", model, hits, strings.Join(bottom, "\n"))
	}
}

func sessionChromeVisible(screen string) bool {
	return strings.Contains(screen, "Ask wonderful") ||
		strings.Contains(screen, "Type to reply") ||
		strings.Contains(screen, "▎ ")
}

func footerModelName(footer string) string {
	footer = strings.TrimSpace(footer)
	if footer == "" {
		return ""
	}
	field := footer
	if i := strings.Index(footer, " · "); i >= 0 {
		field = strings.TrimSpace(footer[:i])
	} else if fields := strings.Fields(footer); len(fields) > 0 {
		field = fields[0]
	}
	if field == "" || strings.HasPrefix(field, "/") || strings.HasPrefix(field, "~") || strings.HasPrefix(field, ".") {
		return ""
	}
	return field
}

func waitNoCursor(t *testing.T, ui pty.Session, timeout time.Duration) {
	t.Helper()
	waitStable(t, ui, func() bool {
		return !strings.Contains(ui.Screen(), "▏")
	}, 200*time.Millisecond, timeout, "composer cursor hidden")
}

func waitIdleReply(t *testing.T, ui pty.Session, marker string) {
	t.Helper()
	waitScreen(t, ui, marker, journeyTurnWait)
	waitGone(t, ui, "Working ·", 15*time.Second)
	waitStable(t, ui, func() bool {
		s := ui.Screen()
		return strings.Contains(s, marker) && !strings.Contains(s, "Working ·")
	}, 300*time.Millisecond, 8*time.Second, "idle assistant reply "+marker)
}

func startJourneyTUI(t *testing.T, cols, rows int, handler func(http.ResponseWriter, *http.Request)) pty.Session {
	t.Helper()
	sse := newFakeSSE(handler)
	t.Cleanup(sse.Close)
	srv := startServer(t, sse.URL)
	ui := startTUI(t, cols, rows, srv)
	waitScreen(t, ui, "Start a task", journeyWait)
	return ui
}

func openSessionWithN(t *testing.T, ui pty.Session) {
	t.Helper()
	sendKeys(t, ui, "\x0e")
	waitScreen(t, ui, "Ask wonderful", journeyWait)
}

func resizeAndAssert(t *testing.T, ui pty.Session, cols, rows int) {
	t.Helper()
	if err := ui.Resize(cols, rows); err != nil {
		t.Fatalf("resize %dx%d: %v", cols, rows, err)
	}
	waitScreen(t, ui, "›", journeyWait)
	waitStable(t, ui, func() bool {
		s := ui.Screen()
		return strings.Contains(s, "›") && !strings.Contains(s, "panic:")
	}, 250*time.Millisecond, 6*time.Second, fmt.Sprintf("redraw after resize %dx%d", cols, rows))
	assertLayoutInvariants(t, ui.Screen(), cols)
	grid := ui.Grid()
	if len(grid) != rows {
		t.Fatalf("grid rows = %d, want %d after resize %dx%d:\n%s", len(grid), rows, cols, rows, ui.Screen())
	}
	for y, row := range grid {
		if len(row) > cols {
			t.Fatalf("grid row %d width = %d, want <= %d after resize %dx%d", y, len(row), cols, cols, rows)
		}
	}
}

// TestJourneyMouseClickFocusAndDashboardRows drives real SGR clicks through
// dashboard composer focus, session prompt unfocus/refocus, and roster rows.
func TestJourneyMouseClickFocusAndDashboardRows(t *testing.T) {
	var hits atomic.Int64
	ui := startJourneyTUI(t, ptyCols, ptyRows, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			writeSSE(w, sseOpenAIText("JOURNEY_HI_OK"))
			return
		}
		writeSSE(w, sseOpenAIText("JOURNEY_TURN2_OK"))
	})
	assertLayoutInvariants(t, ui.Screen(), ptyCols)

	clickText(t, ui, "Start a task")
	waitScreen(t, ui, "▏", journeyWait)
	sendKeys(t, ui, "now say hi\r")
	waitScreen(t, ui, "▎ now say hi", journeyTurnWait)
	waitIdleReply(t, ui, "JOURNEY_HI_OK")
	assertLayoutInvariants(t, ui.Screen(), ptyCols)

	clickText(t, ui, "▎ now say hi")
	waitScreen(t, ui, "Type to reply", journeyWait)
	waitNoCursor(t, ui, journeyWait)

	clickText(t, ui, "Type to reply")
	waitScreen(t, ui, "▏", journeyWait)
	waitGone(t, ui, "Type to reply", journeyWait)
	sendKeys(t, ui, "second turn please\r")
	waitScreen(t, ui, "▎ second turn please", journeyTurnWait)
	waitIdleReply(t, ui, "JOURNEY_TURN2_OK")

	sendKeys(t, ui, "\x1b")
	waitScreen(t, ui, "Type to reply", journeyWait)
	sendKeys(t, ui, "\x1b")
	waitScreen(t, ui, "Start a task", journeyWait)
	waitScreen(t, ui, "now say hi", journeyWait)

	clickText(t, ui, "now say hi")
	waitScreen(t, ui, "▌ now say hi", journeyWait)
	if strings.Contains(ui.Screen(), "Ask wonderful") || strings.Contains(ui.Screen(), "Type to reply") {
		t.Fatalf("first click on session row opened the session:\n%s", ui.Screen())
	}
	if !strings.Contains(ui.Screen(), "Start a task") {
		t.Fatalf("first click left dashboard composer missing:\n%s", ui.Screen())
	}

	clickText(t, ui, "now say hi")
	waitScreen(t, ui, "JOURNEY_TURN2_OK", journeyWait)
	waitScreen(t, ui, "▎ now say hi", journeyWait)
	assertLayoutInvariants(t, ui.Screen(), ptyCols)
}

// TestJourneyWheelScrollAndOverlaysEscapeLadder covers wheel detach/reattach
// plus slash-palette and help-modal Esc dismissal on a real PTY.
func TestJourneyWheelScrollAndOverlaysEscapeLadder(t *testing.T) {
	var body strings.Builder
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&body, "WHEEL_LINE_%03d\n", i)
	}
	body.WriteString("WHEEL_TAIL_OK")
	ui := startJourneyTUI(t, ptyCols, ptyRows, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText(body.String()))
	})
	openSessionWithN(t, ui)
	sendKeys(t, ui, "fill the transcript\r")
	waitIdleReply(t, ui, "WHEEL_TAIL_OK")
	if strings.Contains(ui.Screen(), "WHEEL_LINE_001") {
		t.Fatalf("long transcript already showed the head while following tail:\n%s", ui.Screen())
	}

	wheelCol, wheelRow := 12, 10
	wheelUntil(t, ui, wheelCol, wheelRow, true, func() bool {
		return strings.Contains(ui.Screen(), "↑ Scrolled")
	}, journeyWait, "wheel-up detach from tail")
	if strings.Contains(ui.Screen(), "WHEEL_TAIL_OK") && !strings.Contains(ui.Screen(), "↑ Scrolled") {
		t.Fatalf("wheel up did not detach tail:\n%s", ui.Screen())
	}

	wheelUntil(t, ui, wheelCol, wheelRow, false, func() bool {
		s := ui.Screen()
		return strings.Contains(s, "WHEEL_TAIL_OK") && !strings.Contains(s, "↑ Scrolled")
	}, journeyWait, "wheel-down re-attach to tail")

	sendKeys(t, ui, "/")
	waitScreen(t, ui, "Compact the context now", journeyWait)
	_, palRow, palOK := findText(ui, "Compact the context now")
	compCol, compRow, compOK := findText(ui, "›")
	if !palOK || !compOK {
		t.Fatalf("slash palette or composer missing:\n%s", ui.Screen())
	}
	if palRow >= compRow {
		t.Fatalf("slash palette row %d is not above composer row %d (cols %d/%d):\n%s",
			palRow, compRow, compCol, compCol, ui.Screen())
	}
	assertLayoutInvariants(t, ui.Screen(), ptyCols)

	sendKeys(t, ui, "\x1b[B")
	waitScreen(t, ui, "Compact the context now", 3*time.Second)
	sendKeys(t, ui, "\x1b")
	waitGone(t, ui, "Compact the context now", journeyWait)
	if strings.Contains(ui.Screen(), "↑/↓ select") {
		t.Fatalf("Esc left slash palette chrome on screen:\n%s", ui.Screen())
	}

	sendKeys(t, ui, "?")
	waitScreen(t, ui, "Keybindings", journeyWait)
	screen := ui.Screen()
	if !strings.Contains(screen, "╭") || !strings.Contains(screen, "╰") {
		t.Fatalf("help modal missing intact rounded borders:\n%s", screen)
	}
	assertLayoutInvariants(t, screen, ptyCols)

	sendKeys(t, ui, "stash")
	waitScreen(t, ui, "Filter: stash", journeyWait)
	sendKeys(t, ui, "\x1b")
	waitGone(t, ui, "Keybindings", journeyWait)
	waitGone(t, ui, "Filter: stash", journeyWait)
	screen = ui.Screen()
	for _, ghost := range []string{"Keybindings", "Filter: stash", "type to filter", "Simple vs Vim"} {
		if strings.Contains(screen, ghost) {
			t.Fatalf("help overlay leaked ghost %q after Esc:\n%s", ghost, screen)
		}
	}
	waitScreen(t, ui, "Ask wonderful", journeyWait)
	assertLayoutInvariants(t, ui.Screen(), ptyCols)
}

// TestJourneyMultilineStashAndDynamicResize types a multiline draft, stashes
// it, then resizes the live PTY through several viewports.
func TestJourneyMultilineStashAndDynamicResize(t *testing.T) {
	ui := startJourneyTUI(t, ptyCols, ptyRows, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText("STASH_JOURNEY_OK"))
	})
	openSessionWithN(t, ui)

	sendKeys(t, ui, "first stash line")
	waitScreen(t, ui, "first stash line", journeyWait)
	sendKeys(t, ui, "\x1b\r")
	sendKeys(t, ui, "second stash line")
	waitScreen(t, ui, "second stash line", journeyWait)
	if !strings.Contains(ui.Screen(), "first stash line") {
		t.Fatalf("Alt+Enter dropped the first draft line:\n%s", ui.Screen())
	}

	sendKeys(t, ui, "\x13")
	waitScreen(t, ui, "Stashed", journeyWait)
	if strings.Contains(ui.Screen(), "first stash line") || strings.Contains(ui.Screen(), "second stash line") {
		t.Fatalf("stashed multiline draft still visible:\n%s", ui.Screen())
	}

	sendKeys(t, ui, "send after stash\r")
	waitIdleReply(t, ui, "STASH_JOURNEY_OK")
	waitScreen(t, ui, "first stash line", journeyWait)
	waitScreen(t, ui, "second stash line", journeyWait)
	if strings.Contains(ui.Screen(), "Stashed") {
		t.Fatalf("Stashed caption remained after restore:\n%s", ui.Screen())
	}

	assertLayoutInvariants(t, ui.Screen(), ptyCols)
	for _, sz := range []struct{ cols, rows int }{{50, 20}, {180, 50}, {80, 24}} {
		resizeAndAssert(t, ui, sz.cols, sz.rows)
		if !strings.Contains(ui.Screen(), "STASH_JOURNEY_OK") && !strings.Contains(ui.Screen(), "first stash line") {
			t.Fatalf("resize %dx%d lost session content:\n%s", sz.cols, sz.rows, ui.Screen())
		}
	}
}
