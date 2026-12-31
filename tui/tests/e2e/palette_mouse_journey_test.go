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
)

func longTranscriptBody(prefix, tail string, count int) string {
	var b strings.Builder
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&b, "%s_%03d\n", prefix, i)
	}
	b.WriteString(tail)
	return b.String()
}

// findRowParts returns the 1-indexed (col, row) of parts[0] on the first PTY
// grid line containing every substring in parts.
func findRowParts(ui pty.Session, parts ...string) (col, row int, ok bool) {
	if len(parts) == 0 || parts[0] == "" {
		return 0, 0, false
	}
	for y, cells := range ui.Grid() {
		line := string(cells)
		matched := true
		for _, p := range parts {
			if !strings.Contains(line, p) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		idx := strings.Index(line, parts[0])
		return utf8.RuneCountInString(line[:idx]) + 1, y + 1, true
	}
	return 0, 0, false
}

func waitRowParts(t *testing.T, ui pty.Session, desc string, parts ...string) (col, row int) {
	t.Helper()
	waitStable(t, ui, func() bool {
		_, _, ok := findRowParts(ui, parts...)
		return ok
	}, 80*time.Millisecond, journeyWait, desc)
	c, r, ok := findRowParts(ui, parts...)
	if !ok {
		t.Fatalf("row for %s (%v) vanished:\n%s", desc, parts, ui.Screen())
	}
	return c, r
}

func clickRowParts(t *testing.T, ui pty.Session, desc string, parts ...string) {
	t.Helper()
	col, row := waitRowParts(t, ui, desc, parts...)
	click(ui, col, row)
}

// overlayBackdropAbove locates a 1-indexed point strictly above the rounded
// top border (╭) of the overlay identified by titleSubstr.
func overlayBackdropAbove(t *testing.T, ui pty.Session, titleSubstr string) (col, row int) {
	t.Helper()
	col, titleRow := waitFindText(t, ui, titleSubstr, journeyWait)
	grid := ui.Grid()
	borderRow := titleRow
	for y := titleRow - 1; y >= 0; y-- {
		if strings.Contains(string(grid[y]), "╭") {
			borderRow = y + 1
			break
		}
	}
	backdropRow := borderRow - 1
	if backdropRow < 1 {
		t.Fatalf("no backdrop row above %q (borderRow=%d):\n%s", titleSubstr, borderRow, ui.Screen())
	}
	return col, backdropRow
}

func assertComposerFocusedEmpty(t *testing.T, ui pty.Session, context string) {
	t.Helper()
	waitRowParts(t, ui, context+" focused empty composer", "›", "▏", "Ask wonderful")
}

func assertDraftRoundTrip(t *testing.T, ui pty.Session, probe string) {
	t.Helper()
	sendKeys(t, ui, probe)
	waitRowParts(t, ui, "typed probe "+probe, "› "+probe+"▏")
	sendKeys(t, ui, "\x15")
	assertComposerFocusedEmpty(t, ui, "after clearing probe "+probe)
}

// TestJourneyPaletteMouseAndEffortPicker exercises real PTY mouse clicks on
// slash palette rows, wheel navigation inside slash/arg palettes and the
// /effort picker, backdrop and Esc dismissal, selection, and underlying draft
// and composer focus invariants.
func TestJourneyPaletteMouseAndEffortPicker(t *testing.T) {
	t.Run("slash_palette_mouse_and_dismiss", func(t *testing.T) {
		body := longTranscriptBody("PALETTE_LINE", "PALETTE_TAIL_OK", 50)
		ui := startJourneyTUI(t, ptyCols, ptyRows, func(w http.ResponseWriter, r *http.Request) {
			writeSSE(w, sseOpenAIText(body))
		})
		openSessionWithN(t, ui)
		sendKeys(t, ui, "seed palette transcript\r")
		waitIdleReply(t, ui, "PALETTE_TAIL_OK")

		// Open bare slash palette and verify geometry, single header chrome, and initial selection.
		sendKeys(t, ui, "/")
		palCol, palRow := waitFindText(t, ui, "/ commands", journeyWait)
		_, compRow := waitFindText(t, ui, "›", journeyWait)
		if palRow >= compRow {
			t.Fatalf("slash palette row %d not above composer row %d:\n%s", palRow, compRow, ui.Screen())
		}
		if n := countOccurrences(ui, "/ commands"); n != 1 {
			t.Fatalf("slash palette header duplicated (%d copies):\n%s", n, ui.Screen())
		}
		waitScreen(t, ui, "↑/↓ select", journeyWait)
		waitRowParts(t, ui, "initial slash highlight on /compact", "▌", "/compact")
		assertLayoutInvariants(t, ui.Screen(), ptyCols)

		// Clicking the palette header stays inside the overlay without dismissing or mutating draft.
		click(ui, palCol, palRow)
		waitStable(t, ui, func() bool {
			s := ui.Screen()
			return strings.Contains(s, "/ commands") && strings.Contains(s, "› /▏")
		}, 150*time.Millisecond, journeyWait, "palette header click keeps palette and / draft")

		// Wheel down moves slash selection without scrolling the transcript underneath.
		wheel(ui, palCol, palRow, false)
		waitRowParts(t, ui, "wheel-down slash highlight on /status", "▌", "/status")
		if strings.Contains(ui.Screen(), "↑ Scrolled") {
			t.Fatalf("wheel inside slash palette detached transcript:\n%s", ui.Screen())
		}

		// Backdrop click above palette dismisses it, clears bare "/" trigger, restores session footer.
		bgCol, bgRow := overlayBackdropAbove(t, ui, "/ commands")
		click(ui, bgCol, bgRow)
		waitGone(t, ui, "/ commands", journeyWait)
		waitGone(t, ui, "↑/↓ select", journeyWait)
		waitScreen(t, ui, "Enter send", journeyWait)
		assertComposerFocusedEmpty(t, ui, "after slash backdrop dismiss")
		assertDraftRoundTrip(t, ui, "clean_draft")

		// Filtering and clicking a slash row executes it and consumes the trigger draft.
		sendKeys(t, ui, "/he")
		clickRowParts(t, ui, "slash /help row", "/help", "Show keybindings help")
		waitScreen(t, ui, "Keybindings", journeyWait)
		waitGone(t, ui, "/ commands", journeyWait)
		assertLayoutInvariants(t, ui.Screen(), ptyCols)

		helpBgCol, helpBgRow := overlayBackdropAbove(t, ui, "Keybindings")
		click(ui, helpBgCol, helpBgRow)
		waitGone(t, ui, "Keybindings", journeyWait)
		assertComposerFocusedEmpty(t, ui, "after help backdrop dismiss")
		assertDraftRoundTrip(t, ui, "after_help")

		// Inline "/effort " argument combobox: wheel navigates without scrolling
		// transcript, backdrop dismissal preserves the argument draft and focus,
		// and clicking a row applies effort.set and clears the draft.
		sendKeys(t, ui, "/effort ")
		argCol, argRow := waitFindText(t, ui, "/ effort", journeyWait)
		waitRowParts(t, ui, "initial arg highlight on low", "▌", "low")
		wheel(ui, argCol, argRow, false)
		waitRowParts(t, ui, "wheel-down arg highlight on medium", "▌", "medium")
		if strings.Contains(ui.Screen(), "↑ Scrolled") {
			t.Fatalf("wheel inside /effort arg palette detached transcript:\n%s", ui.Screen())
		}
		argBgCol, argBgRow := overlayBackdropAbove(t, ui, "/ effort")
		click(ui, argBgCol, argBgRow)
		waitGone(t, ui, "/ effort", journeyWait)
		waitRowParts(t, ui, "preserved /effort arg draft after backdrop dismiss", "› /effort ▏")

		// Re-open the inline combobox by clicking the composer with "/effort " draft,
		// then click the "low" option row directly.
		compCol, compRow2 := waitRowParts(t, ui, "composer with /effort draft", "› /effort ▏")
		click(ui, compCol, compRow2)
		waitScreen(t, ui, "/ effort", journeyWait)
		clickRowParts(t, ui, "inline /effort low row", "low", "fastest")
		waitGone(t, ui, "/ effort", journeyWait)
		waitScreen(t, ui, "effort set to low", journeyWait)
		assertComposerFocusedEmpty(t, ui, "after clicking inline /effort low row")
		assertLayoutInvariants(t, ui.Screen(), ptyCols)
	})

	t.Run("effort_picker_wheel_select_and_dismiss", func(t *testing.T) {
		var hits atomic.Int64
		body := longTranscriptBody("EFFORT_LINE", "EFFORT_TAIL_OK", 50)
		ui := startJourneyTUI(t, ptyCols, ptyRows, func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				writeSSE(w, sseOpenAIText(body))
				return
			}
			writeSSE(w, sseOpenAIText("POST_EFFORT_OK"))
		})
		openSessionWithN(t, ui)
		sendKeys(t, ui, "seed effort transcript\r")
		waitIdleReply(t, ui, "EFFORT_TAIL_OK")

		openEffortViaSlashClick := func() (int, int) {
			t.Helper()
			sendKeys(t, ui, "/")
			waitScreen(t, ui, "/ commands", journeyWait)
			clickRowParts(t, ui, "unfiltered slash /effort row", "/effort", "Choose reasoning effort")
			waitScreen(t, ui, "Choose reasoning effort", journeyWait)
			waitGone(t, ui, "/ commands", journeyWait)
			waitScreen(t, ui, "Enter apply", journeyWait)
			screen := ui.Screen()
			if n := countOccurrences(ui, "Choose reasoning effort"); n != 1 {
				t.Fatalf("effort picker title duplicated (%d copies):\n%s", n, screen)
			}
			for _, stale := range []string{"/compact", "/plan-view", "/usage"} {
				if strings.Contains(screen, stale) {
					t.Fatalf("slash leftover %q remained behind effort picker:\n%s", stale, screen)
				}
			}
			assertLayoutInvariants(t, screen, ptyCols)
			return waitFindText(t, ui, "Choose reasoning effort", journeyWait)
		}

		// Open /effort picker by clicking its unfiltered slash palette row and
		// step through options with real mouse wheel events.
		pickCol, pickRow := openEffortViaSlashClick()
		waitRowParts(t, ui, "effort initial selection low", "▌", "low")

		wheel(ui, pickCol, pickRow, false)
		waitRowParts(t, ui, "effort wheel-down to medium", "▌", "medium")
		if _, _, stillLow := findRowParts(ui, "▌", "low"); stillLow {
			t.Fatalf("low remained highlighted after wheel down:\n%s", ui.Screen())
		}

		wheel(ui, pickCol, pickRow, false)
		waitRowParts(t, ui, "effort wheel-down to high", "▌", "high")

		wheel(ui, pickCol, pickRow, true)
		waitRowParts(t, ui, "effort wheel-up back to medium", "▌", "medium")
		if strings.Contains(ui.Screen(), "↑ Scrolled") {
			t.Fatalf("wheel inside effort picker detached transcript:\n%s", ui.Screen())
		}

		// Dismiss via backdrop click: zero effort.set mutation, empty focused draft.
		bgCol, bgRow := overlayBackdropAbove(t, ui, "Choose reasoning effort")
		click(ui, bgCol, bgRow)
		waitGone(t, ui, "Choose reasoning effort", journeyWait)
		waitGone(t, ui, "Enter apply", journeyWait)
		waitScreen(t, ui, "Enter send", journeyWait)
		waitStable(t, ui, func() bool {
			return !strings.Contains(ui.Screen(), "effort set to")
		}, 250*time.Millisecond, journeyWait, "no effort mutation after backdrop dismiss")
		assertComposerFocusedEmpty(t, ui, "after effort backdrop dismiss")
		assertDraftRoundTrip(t, ui, "after_backdrop")

		// Re-open, wheel up to wrap from low -> max, and dismiss with Esc.
		pickCol, pickRow = openEffortViaSlashClick()
		wheel(ui, pickCol, pickRow, true)
		waitRowParts(t, ui, "effort wheel-up wrap to max", "▌", "max")
		sendKeys(t, ui, "\x1b")
		waitGone(t, ui, "Choose reasoning effort", journeyWait)
		waitStable(t, ui, func() bool {
			return !strings.Contains(ui.Screen(), "effort set to")
		}, 250*time.Millisecond, journeyWait, "no effort mutation after Esc dismiss")
		assertComposerFocusedEmpty(t, ui, "after effort Esc dismiss")

		// Re-open, wheel to high, confirm with Enter -> effort.set applies.
		pickCol, pickRow = openEffortViaSlashClick()
		wheel(ui, pickCol, pickRow, false)
		waitRowParts(t, ui, "effort wheel step 1 medium", "▌", "medium")
		wheel(ui, pickCol, pickRow, false)
		waitRowParts(t, ui, "effort wheel step 2 high", "▌", "high")
		sendKeys(t, ui, "\r")
		waitGone(t, ui, "Choose reasoning effort", journeyWait)
		waitScreen(t, ui, "effort set to high", journeyWait)
		assertComposerFocusedEmpty(t, ui, "after selecting high via wheel+Enter")
		assertLayoutInvariants(t, ui.Screen(), ptyCols)

		// Re-open, verify current marker (●) on high, then select max by clicking its row.
		openEffortViaSlashClick()
		waitRowParts(t, ui, "current marker on high", "●", "high")
		clickRowParts(t, ui, "effort picker max row", "max", "maximum reasoning")
		waitGone(t, ui, "Choose reasoning effort", journeyWait)
		waitScreen(t, ui, "effort set to max", journeyWait)
		assertComposerFocusedEmpty(t, ui, "after clicking max row")
		assertLayoutInvariants(t, ui.Screen(), ptyCols)

		// Verify composer focus and submission work end-to-end after picker interactions.
		sendKeys(t, ui, "confirm focus works\r")
		waitScreen(t, ui, "▎ confirm focus works", journeyTurnWait)
		waitIdleReply(t, ui, "POST_EFFORT_OK")
		assertLayoutInvariants(t, ui.Screen(), ptyCols)
	})
}
