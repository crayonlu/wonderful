package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func clickAt(h *harness, x, y int) {
	h.t.Helper()
	_, cmd := h.m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	h.m.RunCmd(cmd)
}

func wheel(h *harness, up bool) {
	h.t.Helper()
	btn := tea.MouseWheelDown
	if up {
		btn = tea.MouseWheelUp
	}
	_, cmd := h.m.Update(tea.MouseWheelMsg{Button: btn})
	h.m.RunCmd(cmd)
}

func findRow(screen, needle string) int {
	for i, l := range strings.Split(screen, "\n") {
		if strings.Contains(ansi.Strip(l), needle) {
			return i
		}
	}
	return -1
}

func displayColOf(line, needle string) int {
	plain := ansi.Strip(line)
	i := strings.Index(plain, needle)
	if i < 0 {
		return -1
	}
	return textutil.Width(plain[:i])
}

func TestHelpModalTwoColumnZeroEllipsis(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	seedSession(h, "s1", "help-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.key("?")
	screen := h.screen()
	plain := ansi.Strip(screen)
	if !strings.Contains(plain, "Keybindings") {
		t.Fatalf("help did not open:\n%s", plain)
	}
	for _, want := range []string{
		"Ctrl+F/O/E", "find · expand · thinking",
		"Ctrl+P/R/M", "commands · resume · model",
		"Enter · Shift/Alt+Enter", "send · newline",
		"Ctrl+J · Ctrl+S", "follow-up · stash",
		"↑/↓ · 1-9 · Enter", "select · confirm · Esc cancel",
		"Shift+↑/↓ · H/L", "prev/next user turn",
		"Tab · Enter", "focus · expand card",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("help missing %q:\n%s", want, plain)
		}
	}
	lines := strings.Split(plain, "\n")
	keybindings, firstSection, helpBottom := -1, -1, -1
	for i, line := range lines {
		if strings.Contains(line, "Keybindings") {
			keybindings = i
		}
		if keybindings >= 0 && firstSection < 0 && (strings.Contains(line, "Dashboard") || strings.Contains(line, "Session & Scrollback")) {
			firstSection = i
		}
		if keybindings >= 0 && helpBottom < 0 && strings.Contains(line, "╰") {
			helpBottom = i
		}
	}
	if helpBottom < 0 {
		t.Fatalf("help card bottom not found:\n%s", plain)
	}
	for i := keybindings; i < helpBottom; i++ {
		if strings.Contains(lines[i], "…") {
			t.Fatalf("help row truncated with ellipsis: %q\n%s", lines[i], plain)
		}
	}
	if keybindings < 0 || firstSection != keybindings+2 {
		t.Fatalf("want one blank row between Keybindings and first section, keybindings=%d first=%d\n%s", keybindings, firstSection, plain)
	}
}

func TestMouseClickSlashPaletteAppliesAndDismisses(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "palette-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/he")
	screen := h.screen()
	helpY := findRow(screen, "/help")
	if helpY < 0 {
		t.Fatalf("slash palette missing /help:\n%s", screen)
	}
	clickAt(h, 20, helpY)
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("clicking /help palette row did not execute it:\n%s", h.screen())
	}
	h.key("esc")

	h.runes("/")
	if !strings.Contains(h.screen(), "/ commands") {
		t.Fatalf("bare / did not open palette:\n%s", h.screen())
	}
	clickAt(h, 8, 5)
	if strings.Contains(h.screen(), "/ commands") {
		t.Fatalf("clicking outside palette did not dismiss it:\n%s", h.screen())
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("bare / draft not cleared after outside click: %q", got)
	}

	h.runes("/")
	before := h.screen()
	wheel(h, false)
	after := h.screen()
	if before == after {
		t.Fatalf("wheel did not move slash palette selection:\n%s", after)
	}
	if strings.Contains(after, "↑ Scrolled") {
		t.Fatalf("palette wheel scrolled the transcript:\n%s", after)
	}

	h.key("esc")
	h.runes("/")
	clickAt(h, 8, 5)
	if strings.Contains(h.screen(), "/ commands") {
		t.Fatalf("setup: palette should be dismissed")
	}
	h.runes("/")
	composerY := -1
	for i, l := range strings.Split(h.screen(), "\n") {
		if strings.Contains(ansi.Strip(l), "›") && strings.Contains(ansi.Strip(l), "/") {
			composerY = i
		}
	}
	if composerY < 0 {
		t.Fatalf("composer slash draft not found:\n%s", h.screen())
	}
	// Close the palette without clearing by clicking the header, then reopen via composer.
	headerY := findRow(h.screen(), "/ commands")
	if headerY >= 0 {
		clickAt(h, 20, headerY)
	}
	if h.m.State().Sessions["s1"].Draft != "/" {
		// Header click is inside the palette and must keep the trigger draft.
		t.Fatalf("palette header click changed draft to %q", h.m.State().Sessions["s1"].Draft)
	}
	clickAt(h, 8, 5)
	h.runes("/")
	clickAt(h, 12, composerY)
	if !strings.Contains(h.screen(), "/ commands") {
		t.Fatalf("clicking composer with / draft did not reopen palette:\n%s", h.screen())
	}
}

func TestMouseWheelMovesPickerWithoutScrollingTranscript(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "picker-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	seedTranscript(h, "s1", 40)
	h.runes("/effort")
	h.key("enter")
	screen := h.screen()
	if !strings.Contains(screen, "Choose reasoning effort") {
		t.Fatalf("effort picker did not open:\n%s", screen)
	}
	if !strings.Contains(screen, "▌ ") {
		t.Fatalf("picker missing selection marker:\n%s", screen)
	}
	wheel(h, false)
	after := h.screen()
	if !strings.Contains(after, "▌ ") || !strings.Contains(after, "medium") {
		t.Fatalf("wheel did not move picker selection:\n%s", after)
	}
	if strings.Contains(after, "↑ Scrolled") {
		t.Fatalf("picker wheel scrolled transcript:\n%s", after)
	}
	clickAt(h, 1, 1)
	if strings.Contains(h.screen(), "Choose reasoning effort") {
		t.Fatalf("clicking outside picker did not dismiss it:\n%s", h.screen())
	}
}

func TestMouseClickComposerPlacesCaretIncludingCJK(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "caret-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("你好世界")
	screen := h.screen()
	row := findRow(screen, "你好世界")
	if row < 0 {
		t.Fatalf("CJK draft not visible:\n%s", screen)
	}
	col := displayColOf(strings.Split(screen, "\n")[row], "你")
	if col < 0 {
		t.Fatalf("could not locate 你 on composer row")
	}
	clickAt(h, col+2, row) // after the first wide rune
	h.runes("X")
	if got := h.m.State().Sessions["s1"].Draft; got != "你X好世界" {
		t.Fatalf("caret after CJK click = draft %q, want 你X好世界", got)
	}
}

func TestDashboardComposerCursorEditorAndWhitespaceGuard(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	h.runes("abcd")
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyLeft}))
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyLeft}))
	h.runes("X")
	plain := strings.ReplaceAll(h.screen(), "▏", "")
	if !strings.Contains(plain, "abXcd") {
		t.Fatalf("dashboard left/insert failed:\n%s", h.screen())
	}
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyHome}))
	h.runes("Y")
	plain = strings.ReplaceAll(h.screen(), "▏", "")
	if !strings.Contains(plain, "YabXcd") {
		t.Fatalf("dashboard Home insert failed:\n%s", h.screen())
	}
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnd}))
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('w')))
	plain = strings.ReplaceAll(h.screen(), "▏", "")
	if strings.Contains(plain, "YabXcd") {
		t.Fatalf("dashboard Ctrl+W did not delete the word:\n%s", h.screen())
	}
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('u')))
	plain = strings.ReplaceAll(h.screen(), "▏", "")
	if strings.Contains(plain, "Yab") {
		t.Fatalf("dashboard Ctrl+U did not clear the draft:\n%s", h.screen())
	}

	h.runes("   ")
	h.key("enter")
	if h.rpc.callCount("session/new") != 0 {
		t.Fatalf("whitespace-only Enter spawned a session")
	}
}

func TestMouseClickTogglesThinkingAndToolCards(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "card-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc1",
			"title":         "edit main.go",
			"kind":          "edit",
			"status":        "completed",
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]any{"type": "text", "text": "THINK_HEAD hidden tail THINK_TAIL_OK"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})
	h.key("esc")
	screen := h.screen()
	thinkY := findRow(screen, "thinking")
	toolY := findRow(screen, "edit main.go")
	if thinkY < 0 || toolY < 0 {
		t.Fatalf("thinking/tool rows missing:\n%s", screen)
	}
	clickAt(h, 12, thinkY)
	var thinkExp, toolExp bool
	for _, e := range h.m.State().Sessions["s1"].Entries {
		switch e.Kind {
		case reducer.EntryThinking:
			thinkExp = e.Expanded
		case reducer.EntryToolCall:
			toolExp = e.Expanded
		}
	}
	if !thinkExp {
		t.Fatal("clicking thinking block did not expand it")
	}
	if toolExp {
		t.Fatal("clicking thinking block expanded the tool card")
	}
	clickAt(h, 12, findRow(h.screen(), "edit main.go"))
	toolExp = false
	for _, e := range h.m.State().Sessions["s1"].Entries {
		if e.Kind == reducer.EntryToolCall {
			toolExp = e.Expanded
		}
	}
	if !toolExp {
		t.Fatal("clicking tool card did not expand it")
	}
}

func TestMouseClickOutsideHelpDismisses(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "help-click", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.key("?")
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("help did not open:\n%s", h.screen())
	}
	clickAt(h, 1, 1)
	if strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("clicking outside help did not dismiss it:\n%s", h.screen())
	}
}

func TestDashboardSearchCaretFilterPillAndPermissionFooter(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedThreeSessions(h)

	h.key("/")
	h.runes("beta")
	screen := h.screen()
	if !strings.Contains(screen, "╭ Search ") || !strings.Contains(screen, "› beta▏") {
		t.Fatalf("dashboard search caret missing:\n%s", screen)
	}
	footer := strings.Split(screen, "\n")
	last := footer[len(footer)-1]
	if !strings.Contains(last, "Enter open") || !strings.Contains(last, "Esc clear") {
		t.Fatalf("dashboard search footer hints missing: %q", last)
	}
	h.key("esc")
	screen = h.screen()
	if strings.Contains(screen, "╭ Search ") {
		t.Fatalf("first Esc did not leave search mode:\n%s", screen)
	}
	if !strings.Contains(screen, `Filtered: "beta"`) || !strings.Contains(screen, "Esc clear") {
		t.Fatalf("filter pill missing after first Esc:\n%s", screen)
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Filtered:") {
		t.Fatalf("second Esc did not clear filter pill:\n%s", h.screen())
	}

	seedSession(h, "s1", "perm-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.request("session/request_permission", `"req-wave2"`, permissionRequest("int-wave2", "/workspace/auth.go"))
	screen = h.screen()
	last = strings.Split(screen, "\n")[len(strings.Split(screen, "\n"))-1]
	if !strings.Contains(last, "Enter allow") || !strings.Contains(last, "Esc reject") {
		t.Fatalf("permission footer hints missing: %q\n%s", last, screen)
	}
}

func TestReturnToDashboardHighlightsActiveSession(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedThreeSessions(h)
	h.selectDashboardRow("beta-session")
	h.key("enter")
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("Enter did not open beta-session")
	}
	if h.m.PromptFocused() {
		h.key("esc")
	}
	h.key("esc")
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("Esc did not return to dashboard")
	}
	if !strings.Contains(h.screen(), "▌ beta-session") {
		t.Fatalf("returning to dashboard did not highlight active session:\n%s", h.screen())
	}

	h.key("enter")
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl}))
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("Ctrl+\\ did not return to dashboard")
	}
	if !strings.Contains(h.screen(), "▌ beta-session") {
		t.Fatalf("Ctrl+\\ return did not highlight active session:\n%s", h.screen())
	}
}
