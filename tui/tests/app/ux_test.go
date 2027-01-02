package app_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func ctrlRune(ch rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: ch, Text: string(ch), Mod: tea.ModCtrl}
}

func altEnter() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}
}

// colorFG returns the foreground SGR parameter emitted by lipgloss for an
// ANSI-16 colour index ("0"-"15") or hex RGB string.
func colorFG(c string) string {
	if n, err := strconv.Atoi(c); err == nil {
		if n >= 0 && n <= 7 {
			return fmt.Sprintf("%d", 30+n)
		}
		if n >= 8 && n <= 15 {
			return fmt.Sprintf("%d", 90+(n-8))
		}
	}
	if len(c) == 7 && c[0] == '#' {
		channels := make([]uint64, 3)
		for i := range channels {
			v, err := strconv.ParseUint(c[1+i*2:3+i*2], 16, 8)
			if err != nil {
				return ""
			}
			channels[i] = v
		}
		return fmt.Sprintf("38;2;%d;%d;%d", channels[0], channels[1], channels[2])
	}
	return ""
}

func navKey(h *harness, code rune) {
	keyPress(h, tea.KeyPressMsg{Code: code})
}

func writeTempFile(dir, name, content string) error {
	return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
}

func rawScreen(h *harness) string { return h.m.View().Content }

func keyPress(h *harness, k tea.KeyPressMsg) { h.m.RunCmd(h.m.ApplyKey(k)) }

func TestUXCursorAwareEditor(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "editor-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("hello world")
	if got := h.m.State().Sessions["s1"].Draft; got != "hello world" {
		t.Fatalf("initial draft = %q", got)
	}
	// Move cursor before "world" (pos 5) and insert CJK at the cursor.
	for range 5 {
		navKey(h, tea.KeyLeft)
	}
	h.runes("中文 ")
	if got := h.m.State().Sessions["s1"].Draft; got != "hello 中文 world" {
		t.Fatalf("CJK mid-string insert = %q", got)
	}
	if !strings.Contains(h.screen(), "hello 中文 ▏world") {
		t.Fatalf("cursor ▏ not rendered at rune offset:\n%s", h.screen())
	}

	// Ctrl+A / Home jumps to start; Delete removes rune at cursor.
	keyPress(h, ctrlRune('a'))
	navKey(h, tea.KeyDelete)
	if got := h.m.State().Sessions["s1"].Draft; got != "ello 中文 world" {
		t.Fatalf("Delete at start = %q", got)
	}
	navKey(h, tea.KeyRight)
	h.key("backspace")
	if got := h.m.State().Sessions["s1"].Draft; got != "llo 中文 world" {
		t.Fatalf("Backspace after Right = %q", got)
	}

	// End / Ctrl+E jumps to end; Ctrl+W deletes previous word.
	keyPress(h, ctrlRune('e'))
	keyPress(h, ctrlRune('w'))
	if got := h.m.State().Sessions["s1"].Draft; got != "llo 中文 " {
		t.Fatalf("Ctrl+W = %q", got)
	}
	keyPress(h, ctrlRune('u'))
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("Ctrl+U = %q", got)
	}

	// Alt+Enter inserts a newline; Ctrl+K deletes to end of line.
	h.runes("first line")
	keyPress(h, altEnter())
	h.runes("second line")
	if got := h.m.State().Sessions["s1"].Draft; got != "first line\nsecond line" {
		t.Fatalf("Alt+Enter newline = %q", got)
	}
	if n := strings.Count(h.screen(), "› "); n < 1 {
		t.Fatalf("composer prefix missing:\n%s", h.screen())
	}
	keyPress(h, ctrlRune('a'))
	for range 5 {
		navKey(h, tea.KeyRight)
	}
	keyPress(h, ctrlRune('k'))
	if got := h.m.State().Sessions["s1"].Draft; got != "first line\nsecon" {
		t.Fatalf("Ctrl+K = %q", got)
	}

	// History recall places the cursor at the end of the recalled prompt; the
	// history modal owns keys while open, so the composer caret appears once
	// the selection is kept and the modal closes.
	h.key("enter")
	h.key("up")
	if got := h.m.State().Sessions["s1"].Draft; got != "first line\nsecon" {
		t.Fatalf("HistoryPrev = %q", got)
	}
	h.key("enter")
	if !strings.Contains(h.screen(), "secon▏") {
		t.Fatalf("history cursor not at end:\n%s", h.screen())
	}
}

func TestUXHelpOverlayDashboardScrollbackAndPrompt(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "help-session", "/tmp", "idle")
	seedThreeSessions(h)

	// Dashboard '?' opens the centered rounded keybindings cheat sheet.
	before := h.screen()
	h.key("?")
	screen := h.screen()
	for _, want := range []string{"╭", "╰", "Keybindings", "Dashboard", "Session & Scrollback", "Prompt Editor", "Modals", "Simple vs Vim"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("help overlay missing %q:\n%s", want, screen)
		}
	}
	h.key("?")
	if strings.Contains(h.screen(), "Keybindings") || h.screen() != before {
		t.Fatalf("? did not close help cleanly:\n%s", h.screen())
	}
	h.key("?")
	h.key("esc")
	if strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("Esc did not close help:\n%s", h.screen())
	}

	// Scrollback '?' opens help without touching the draft.
	h.m.SelectSession("s1")
	h.runes("draft")
	h.key("esc")
	h.key("?")
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("scrollback help did not open:\n%s", h.screen())
	}
	h.key("esc")
	if h.m.State().View != reducer.ViewSession || h.m.State().Sessions["s1"].Draft != "draft" {
		t.Fatalf("closing help changed view or draft")
	}

	// In CtxPrompt '?' is a literal character, not the help overlay.
	h.key("j")
	h.runes("?")
	if got := h.m.State().Sessions["s1"].Draft; got != "draftj?" {
		t.Fatalf("literal ? in prompt = %q", got)
	}
	if strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("? in prompt opened help")
	}

	// /help command opens the same overlay.
	for range 7 {
		h.key("backspace")
	}
	h.runes("/help")
	h.key("enter")
	if !strings.Contains(h.screen(), "Keybindings") || h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("/help did not open help locally:\n%s", h.screen())
	}
}

func TestUXPaletteAnchoredAboveComposer(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "palette-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	prevLen := 0
	for _, tc := range []struct {
		typed string
		want  string
	}{
		{"/compact", "/compact"},
		{"@RE", "@README.md"},
	} {
		if tc.typed[0] == '@' {
			// Provide a file in the session cwd for the @ palette.
			ws := t.TempDir()
			if err := writeTempFile(ws, "README.md", "# hi"); err != nil {
				t.Fatal(err)
			}
			row := map[string]any{
				"sessionId": "s1", "title": "palette-session", "cwd": ws,
				"activity": "idle", "modelId": "fake/model",
				"lastChangeUnixMs": h.clock.UnixMilli(),
			}
			h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
		}
		for range prevLen {
			h.key("backspace")
		}
		h.runes(tc.typed)
		prevLen = len(tc.typed)
		lines := strings.Split(h.screen(), "\n")
		composerLine := -1
		for i, l := range lines {
			if strings.Contains(l, "› "+tc.typed) {
				composerLine = i
				break
			}
		}
		boxLast := -1
		for i, l := range lines {
			// 0854 draws the composer itself as a rounded box, so only consider
			// box rows strictly above the composer content line.
			if i >= composerLine {
				break
			}
			if strings.Contains(l, "╭") || strings.Contains(l, "╰") || strings.Contains(l, "╯") || strings.Contains(l, "╮") {
				if boxLast < i {
					boxLast = i
				}
			}
		}
		if boxLast < 0 || composerLine < 0 || boxLast >= composerLine {
			t.Fatalf("palette %q not strictly above composer (boxLast=%d composer=%d):\n%s",
				tc.typed, boxLast, composerLine, h.screen())
		}
		if !strings.Contains(h.screen(), tc.want) {
			t.Fatalf("palette missing %q:\n%s", tc.want, h.screen())
		}
		if !strings.Contains(h.screen(), "▏") {
			t.Fatalf("composer cursor lost while palette open:\n%s", h.screen())
		}
	}
}

func TestUXDashboardEmptyStateShortcutsAndFooter(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	screen := h.screen()
	for _, want := range []string{
		"◆ wonderful",
		"No active sessions",
		"Type a task below to begin",
		"n new · / search · Del delete · Tab peek · ? help",
		"Start a task…",
	} {
		if !strings.Contains(screen, want) {
			t.Fatalf("dashboard empty state missing %q:\n%s", want, screen)
		}
	}
	for _, dead := range []string{"+ New Agent", "Open Previous", "worktree: off", "0% ctx", "[n] New", "[SIMPLE]", "◆ wonderful / Dashboard"} {
		if strings.Contains(screen, dead) {
			t.Fatalf("dead/unrelated dashboard text %q present:\n%s", dead, screen)
		}
	}
}

func TestUXDashboardTabPeekEscAndDeleteArm(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "peek-session", "/tmp", "idle")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": "preview-body-marker"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.key("down")
	h.key("tab")
	if !strings.Contains(h.screen(), "preview · peek-session") || !strings.Contains(h.screen(), "preview-body-marker") {
		t.Fatalf("Tab did not open peek panel:\n%s", h.screen())
	}
	h.key("esc")
	if strings.Contains(h.screen(), "preview ·") {
		t.Fatalf("Esc did not close peek panel:\n%s", h.screen())
	}
	h.key("tab")
	h.key("?")
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("? did not open help with peek open")
	}
	h.key("esc")

	// Delete-arm warning banner must be unmistakable.
	h.key("delete")
	if !strings.Contains(h.screen(), `Press Delete again to delete "peek-session" · Esc to cancel`) {
		t.Fatalf("delete-arm banner missing:\n%s", h.screen())
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Press Delete again") {
		t.Fatalf("Esc did not cancel delete arm")
	}
	// Quick dispatch letter must still work (never swallowed by peek/help).
	h.runes("x")
	if h.m.State().View != reducer.ViewSession || h.m.State().Sessions["s1"].Draft != "x" {
		t.Fatalf("quick dispatch broken: view=%v draft=%q", h.m.State().View, h.m.State().Sessions["s1"].Draft)
	}
}

func TestAppLongTranscriptFollowTailAndScrollback(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	seedSession(h, "s1", "scroll-session", "/tmp", "idle")
	seedTranscript(h, "s1", 60)
	h.m.SelectSession("s1")

	// Follow-tail must render the tail of the transcript, not entry 0.
	screen := h.screen()
	if !strings.Contains(screen, "scroll-line-060") {
		t.Fatalf("follow-tail screen missing scroll-line-060:\n%s", screen)
	}
	if strings.Contains(screen, "scroll-line-001") {
		t.Fatalf("follow-tail screen leaked scroll-line-001:\n%s", screen)
	}

	// Esc + PageUp detaches from the tail and scrolls one page up; a second
	// PageUp reaches the top and reveals scroll-line-001.
	h.key("esc")
	h.key("pgup")
	screen = h.screen()
	if !strings.Contains(screen, "↑ Scrolled · End to follow") {
		t.Fatalf("scrollback screen missing detached-tail pill:\n%s", screen)
	}
	for range 8 {
		if h.m.ScrollTop() == 0 {
			break
		}
		h.key("pgup")
	}
	screen = h.screen()
	if !strings.Contains(screen, "scroll-line-001") {
		t.Fatalf("scrollback screen missing earlier line scroll-line-001:\n%s", screen)
	}
	if strings.Contains(screen, "scroll-line-060") {
		t.Fatalf("scrollback screen still shows tail scroll-line-060:\n%s", screen)
	}
}
