package app_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/rewind"
	"github.com/crayonlu/wonderful/tui/subagents"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func helpModalCardLines(screen string) []string {
	plain := ansi.Strip(screen)
	lines := strings.Split(plain, "\n")
	top, bottom := -1, -1
	for i, l := range lines {
		if top < 0 && strings.Contains(l, "╭") {
			// Ensure this is the help card by looking ahead for Keybindings.
			for j := i + 1; j < len(lines) && j <= i+4; j++ {
				if strings.Contains(lines[j], "Keybindings") {
					top = i
					break
				}
			}
		}
		if top >= 0 && i > top && strings.Contains(l, "╰") {
			bottom = i
			break
		}
	}
	if top < 0 || bottom < 0 {
		return nil
	}
	var inner []string
	for i := top + 1; i < bottom; i++ {
		l := lines[i]
		if a := strings.Index(l, "│"); a >= 0 {
			if b := strings.LastIndex(l, "│"); b > a {
				inner = append(inner, l[a+len("│"):b])
			}
		}
	}
	return inner
}

func isHelpHeadingLine(line string) bool {
	s := strings.TrimSpace(line)
	switch s {
	case "Dashboard", "Session & Scrollback", "Prompt Editor", "Modals", "Simple vs Vim":
		return true
	}
	return false
}

func TestModalsPolishHelpDesktopTwoColAlignment(t *testing.T) {
	for _, sz := range []struct{ w, h int }{{160, 40}, {108, 36}} {
		t.Run(fmt.Sprintf("%dx%d", sz.w, sz.h), func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			h.m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
			seedSession(h, "s1", "help-align", "/tmp", "idle")
			h.m.SelectSession("s1")
			h.key("?")

			inner := helpModalCardLines(h.screen())
			if len(inner) == 0 {
				t.Fatalf("help modal card not found:\n%s", ansi.Strip(h.screen()))
			}
			// Verify 1 blank separator line immediately after Keybindings title.
			titleIdx := -1
			for i, l := range inner {
				if strings.Contains(l, "Keybindings") {
					titleIdx = i
					break
				}
			}
			if titleIdx < 0 || titleIdx+2 >= len(inner) {
				t.Fatalf("Keybindings title missing:\n%s", strings.Join(inner, "\n"))
			}
			if strings.TrimSpace(inner[titleIdx+1]) != "" {
				t.Fatalf("want blank separator line after Keybindings, got %q", inner[titleIdx+1])
			}
			if strings.TrimSpace(inner[titleIdx+2]) == "" {
				t.Fatalf("want first section immediately after single blank separator:\n%s", strings.Join(inner, "\n"))
			}

			// Verify zero ellipsis across the entire help card.
			for _, l := range inner {
				if strings.Contains(l, "…") {
					t.Fatalf("unexpected ellipsis in desktop help row: %q", l)
				}
			}

			// Every left-column description must start at the exact same display column.
			leftDescs := []string{
				"select · open · new",
				"search · peek · group · pin",
				"commands · resume",
				"move · line start/end",
				"delete · word · lines",
				"send · newline",
				"newline/queue · stash",
				"select · confirm · cancel",
			}
			leftCol := -1
			for _, desc := range leftDescs {
				col := -1
				for _, l := range inner {
					if c := displayColOf(l, desc); c >= 0 {
						col = c
						break
					}
				}
				if col < 0 {
					t.Fatalf("left description %q not found:\n%s", desc, strings.Join(inner, "\n"))
				}
				if leftCol < 0 {
					leftCol = col
				} else if col != leftCol {
					t.Fatalf("left description %q at col %d, want uniform col %d:\n%s", desc, col, leftCol, strings.Join(inner, "\n"))
				}
			}

			// Every right-column description must also align at a uniform display column.
			rightDescs := []string{
				"scroll (list focus)",
				"prev/next user turn",
				"focus · expand (list)",
				"half-page scroll",
				"home · cycle session",
				"find · expand cards",
				"commands · resume · model",
				"resume · exit",
				"type to focus & insert",
				"j/k · i · h/l fold",
			}
			rightCol := -1
			for _, desc := range rightDescs {
				col := -1
				for _, l := range inner {
					if c := displayColOf(l, desc); c >= 0 {
						col = c
						break
					}
				}
				if col < 0 {
					t.Fatalf("right description %q not found:\n%s", desc, strings.Join(inner, "\n"))
				}
				if rightCol < 0 {
					rightCol = col
				} else if col != rightCol {
					t.Fatalf("right description %q at col %d, want uniform col %d:\n%s", desc, col, rightCol, strings.Join(inner, "\n"))
				}
			}
		})
	}
}

func TestModalsPolishHelpCompactScrollAndNoOrphanHeading(t *testing.T) {
	checkNoOrphan := func(t *testing.T, label, screen string) []string {
		t.Helper()
		inner := helpModalCardLines(screen)
		if len(inner) == 0 {
			t.Fatalf("%s: help card not found:\n%s", label, ansi.Strip(screen))
		}
		var nonEmpty []string
		for _, l := range inner {
			if strings.TrimSpace(l) != "" {
				nonEmpty = append(nonEmpty, l)
			}
		}
		if len(nonEmpty) < 2 {
			t.Fatalf("%s: help card unexpectedly empty:\n%s", label, strings.Join(inner, "\n"))
		}
		lastContent := nonEmpty[len(nonEmpty)-1]
		if strings.Contains(lastContent, "scroll") && len(nonEmpty) >= 2 {
			lastContent = nonEmpty[len(nonEmpty)-2]
		}
		if isHelpHeadingLine(lastContent) {
			t.Fatalf("%s: orphan section heading %q at bottom of help modal:\n%s",
				label, strings.TrimSpace(lastContent), strings.Join(inner, "\n"))
		}
		return inner
	}

	for _, sz := range []struct{ w, h int }{{80, 24}, {64, 20}} {
		t.Run(fmt.Sprintf("%dx%d", sz.w, sz.h), func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			h.m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
			seedSession(h, "s1", "help-compact", "/tmp", "idle")
			h.m.SelectSession("s1")
			h.key("?")

			inner := checkNoOrphan(t, "initial scroll=0", h.screen())
			// Confirm 1 blank separator line after Keybindings title even in single-column mode.
			titleIdx := -1
			for i, l := range inner {
				if strings.Contains(l, "Keybindings") {
					titleIdx = i
					break
				}
			}
			if titleIdx < 0 || titleIdx+1 >= len(inner) || strings.TrimSpace(inner[titleIdx+1]) != "" {
				t.Fatalf("compact help missing blank separator after Keybindings:\n%s", strings.Join(inner, "\n"))
			}
			// Must advertise scroll hint when content overflows.
			joined := strings.Join(inner, "\n")
			if !strings.Contains(joined, "scroll") || !strings.Contains(joined, "↓") {
				t.Fatalf("compact help missing scroll hint:\n%s", joined)
			}

			// Step through every single scroll position using down/j/wheel and verify no orphan heading ever appears.
			sawBottom := false
			for step := 1; step <= 25; step++ {
				switch step % 3 {
				case 0:
					wheel(h, false)
				case 1:
					h.key("down")
				default:
					h.key("j")
				}
				cur := checkNoOrphan(t, fmt.Sprintf("scroll down step %d", step), h.screen())
				if strings.Contains(strings.Join(cur, "\n"), "j/k · i · h/l fold") {
					sawBottom = true
				}
			}
			if !sawBottom {
				t.Fatalf("scrolling down never reached Simple vs Vim bottom row:\n%s", ansi.Strip(h.screen()))
			}

			// Scroll back up via pgup, k, up, and mouse wheel up.
			h.key("pgup")
			checkNoOrphan(t, "after pgup", h.screen())
			for step := 1; step <= 15; step++ {
				switch step % 3 {
				case 0:
					wheel(h, true)
				case 1:
					h.key("up")
				default:
					h.key("k")
				}
				checkNoOrphan(t, fmt.Sprintf("scroll up step %d", step), h.screen())
			}
			if !strings.Contains(ansi.Strip(h.screen()), "Dashboard") {
				t.Fatalf("scrolling back up did not return to Dashboard:\n%s", ansi.Strip(h.screen()))
			}

			// Scroll to bottom via pgdown, then close and reopen: scroll must reset to 0.
			h.key("pgdown")
			h.key("pgdown")
			h.key("pgdown")
			h.key("esc")
			h.key("?")
			reopened := strings.Join(checkNoOrphan(t, "reopened", h.screen()), "\n")
			if !strings.Contains(reopened, "Dashboard") || strings.Contains(reopened, "↑ ") {
				t.Fatalf("reopening help did not reset helpScroll to 0:\n%s", reopened)
			}
		})
	}
}

func TestModalsPolishBlockViewerWrapsLongLines(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 64, Height: 14})
	seedSession(h, "s1", "wrap-session", "/tmp", "idle")

	longLine := "HEAD_MARKER " + strings.Repeat("alpha ", 24) + "MID_MARKER " + strings.Repeat("beta ", 24) + "TAIL_MARKER_END"
	extraLines := make([]string, 0, 12)
	extraLines = append(extraLines, longLine)
	for i := 1; i <= 10; i++ {
		extraLines = append(extraLines, fmt.Sprintf("paragraph-%02d %s end-%02d", i, strings.Repeat("word ", 16), i))
	}
	notifyText(h, "s1", strings.Join(extraLines, "\n"), 1)
	h.m.SelectSession("s1")

	h.key("tab")
	h.key("v")

	screen := ansi.Strip(h.screen())
	if !strings.Contains(screen, "HEAD_MARKER") {
		t.Fatalf("block viewer missing HEAD_MARKER:\n%s", screen)
	}
	if !strings.Contains(screen, "MID_MARKER") || !strings.Contains(screen, "TAIL_MARKER_END") {
		t.Fatalf("long line truncated instead of wrapped (missing MID/TAIL):\n%s", screen)
	}
	for i, line := range strings.Split(screen, "\n") {
		if textutil.Width(line) > 64 {
			t.Fatalf("block viewer line %d overflows width 64 (%d): %q", i, textutil.Width(line), line)
		}
	}

	// Scroll down through wrapped lines to ensure maxScroll matches wrapped length and reveals the final wrapped tail.
	for range 8 {
		h.key("pgdown")
	}
	bottom := ansi.Strip(h.screen())
	if !strings.Contains(bottom, "end-10") {
		t.Fatalf("scrolling wrapped block viewer did not reach final wrapped tail end-10:\n%s", bottom)
	}
}

func TestModalsPolishSubagentsSubtractionAndColorRestraint(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))

	// Card renders must not duplicate "needs input" or "unknown".
	needsCard := subagents.RenderCard(reducer.SubagentView{
		ID: "c2", Title: "tester", Description: "run tests", State: "requires_action",
	})
	if c := strings.Count(needsCard, "needs input"); c != 1 {
		t.Fatalf("RenderCard(requires_action) repeated 'needs input' %d times: %q", c, needsCard)
	}
	unkCard := subagents.RenderCard(reducer.SubagentView{
		ID: "c3", Title: "mystery", State: "mystery_state",
	})
	if c := strings.Count(unkCard, "unknown"); c != 1 {
		t.Fatalf("RenderCard(unknown) repeated 'unknown' %d times: %q", c, unkCard)
	}

	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "p1", "parent-session", "/tmp", "idle")
	announceSubagent(h, "p1", "c1", "alpha-worker", "running", true, 1)
	announceSubagent(h, "p1", "c2", "beta-tester", "requires_action", false, 2)
	h.m.SelectSession("p1")

	// Extract the theme accent SGR escape sequence for comparison.
	th := theme.Detect(func(k string) string {
		if k == "WF_THEME" {
			return "wonderful-night"
		}
		return ""
	}, theme.TrueColor)
	accentSample := th.Style("accent").Render("X")
	accentPrefix := strings.Split(accentSample, "X")[0]
	if accentPrefix == "" {
		t.Fatal("expected non-empty ANSI accent sequence under truecolor theme")
	}

	findRawLine := func(raw, needle string) string {
		for _, l := range strings.Split(raw, "\n") {
			if strings.Contains(ansi.Strip(l), needle) {
				return l
			}
		}
		return ""
	}

	// Initially no card is selected: neither card should use accent foreground.
	raw := h.m.View().Content
	c1Raw := findRawLine(raw, "alpha-worker")
	c2Raw := findRawLine(raw, "beta-tester")
	if c1Raw == "" || c2Raw == "" {
		t.Fatalf("subagent cards missing:\n%s", ansi.Strip(raw))
	}
	if strings.Contains(c1Raw, accentPrefix) || strings.Contains(c2Raw, accentPrefix) {
		t.Fatalf("unselected subagent card painted with accent:\nc1=%q\nc2=%q", c1Raw, c2Raw)
	}
	if c := strings.Count(ansi.Strip(c2Raw), "needs input"); c != 1 {
		t.Fatalf("rendered requires_action card repeated 'needs input' %d times: %q", c, ansi.Strip(c2Raw))
	}

	// Select c1: c1 gets accent styling, c2 remains in default foreground.
	h.key("down")
	raw = h.m.View().Content
	c1Raw = findRawLine(raw, "alpha-worker")
	c2Raw = findRawLine(raw, "beta-tester")
	if !strings.Contains(c1Raw, "▌ ") {
		t.Fatalf("selected subagent card missing selection marker: %q", ansi.Strip(c1Raw))
	}
	if strings.Contains(c2Raw, accentPrefix) {
		t.Fatalf("unselected subagent card still painted with accent after selecting sibling: %q", c2Raw)
	}

	// Open child c1 and verify boilerplate phrases are not repeated across header & footer.
	h.key("enter")
	childPlain := ansi.Strip(h.screen())
	for _, phrase := range []string{"read-only observer", "Esc returns to parent", "Ctrl+X cancels"} {
		if c := strings.Count(childPlain, phrase); c != 1 {
			t.Fatalf("child detail repeated %q %d times (want 1):\n%s", phrase, c, childPlain)
		}
	}
}

func TestModalsPolishRewindWindowingAroundSelected(t *testing.T) {
	const total = 15
	pts := make([]rewind.RewindPointView, total)
	for i := range total {
		pts[i] = rewind.RewindPointView{
			EntryID:       uint64(100 + i),
			CreatedAt:     fmt.Sprintf("2026-12-31T10:%02d:00Z", i),
			FileSnapshots: i % 4,
			PromptPreview: fmt.Sprintf("checkpoint prompt %02d", i),
		}
	}

	for _, height := range []int{9, 7, 6} {
		t.Run(fmt.Sprintf("height=%d", height), func(t *testing.T) {
			s := rewind.NewUI()
			s.SetPoints(pts, false)
			for sel := range total {
				s.Selected = sel
				out := rewind.Render(s, 80, height, theme.Terminal())
				lines := strings.Split(out, "\n")
				if len(lines) != height {
					t.Fatalf("sel=%d: got %d lines, want %d", sel, len(lines), height)
				}
				for i, l := range lines {
					if textutil.Width(l) != 80 {
						t.Fatalf("sel=%d line %d width=%d, want 80: %q", sel, i, textutil.Width(l), l)
					}
				}
				wantSelected := fmt.Sprintf("▌ #%d ", pts[sel].EntryID)
				if !strings.Contains(out, wantSelected) {
					t.Fatalf("sel=%d: selected checkpoint %q not visible:\n%s", sel, wantSelected, out)
				}
				if !strings.Contains(out, "Esc close") {
					t.Fatalf("sel=%d: footer hint clipped off:\n%s", sel, out)
				}
				if sel == 0 && !strings.Contains(out, "↓ ") {
					t.Fatalf("sel=0: missing bottom overflow indicator:\n%s", out)
				}
				if sel == total-1 && !strings.Contains(out, "↑ ") {
					t.Fatalf("sel=%d: missing top overflow indicator:\n%s", sel, out)
				}
				if height >= 7 && sel == total/2 {
					if !strings.Contains(out, "↑ ") || !strings.Contains(out, "↓ ") {
						t.Fatalf("sel=%d: middle selection missing both ↑ and ↓ indicators:\n%s", sel, out)
					}
				}
			}
		})
	}
}
