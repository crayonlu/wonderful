package app_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func backgroundRGB(hex string) string {
	return strings.Replace(colorRGB(hex), "38;2;", "48;2;", 1)
}

func seedAgentText(h *harness, sid string, seq int, text string) {
	h.t.Helper()
	h.notify("session/update", map[string]any{
		"sessionId": sid,
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": text},
		},
		"_meta": map[string]any{"com.wonderful/seq": seq},
	})
}

func assertFullWidthClearedRows(t *testing.T, raw string, width int) []string {
	t.Helper()
	lines := strings.Split(raw, "\n")
	for i, l := range lines {
		if w := textutil.Width(l); w != width {
			t.Fatalf("row %d visible width = %d, want %d", i, w, width)
		}
	}
	return lines
}

// assertModalCardOpaque checks the rounded-border rows of a centered modal card
// while allowing the session header and transcript rows above/below the card to
// stay visible.
func assertModalCardOpaque(t *testing.T, lines []string, bg, label string) {
	t.Helper()
	if !strings.Contains(ansi.Strip(lines[0]), "overlay-session") {
		t.Fatalf("%s wiped session header row:\n%s", label, lines[0])
	}
	first, last := -1, -1
	for i, l := range lines {
		plain := ansi.Strip(l)
		if strings.Contains(plain, "╭") {
			first = i
		}
		if first >= 0 && strings.Contains(plain, "╰") {
			last = i
			break
		}
	}
	if first < 0 || last <= first {
		t.Fatalf("%s card not found:\n%s", label, strings.Join(lines, "\n"))
	}
	for i := first; i <= last; i++ {
		if strings.Contains(ansi.Strip(lines[i]), "UNDERLYING_SENTINEL") {
			t.Fatalf("%s card row %d leaked transcript:\n%s", label, i, lines[i])
		}
		if !strings.Contains(lines[i], bg) {
			t.Fatalf("%s card row %d lacks theme background:\n%s", label, i, lines[i])
		}
	}
}

func TestAppOverlayClearsUnderlyingTranscript(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	const width = 100
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "overlay-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	// 0849 reserves the last row for the shortcuts bar and 0854's composer box
	// adds a top/bottom edge, so keep the seeded transcript inside the viewport.
	var transcript strings.Builder
	for i := range 22 {
		fmt.Fprintf(&transcript, "UNDERLYING_SENTINEL_%02d_CHANGE_FOR_CORRECTNESS_W_CONTEXT_TOKEN_STATUS\n", i)
	}
	seedAgentText(h, "s1", 1, transcript.String())
	if !strings.Contains(h.screen(), "UNDERLYING_SENTINEL_00") {
		t.Fatalf("transcript sentinel not visible before overlay:\n%s", h.screen())
	}

	bg := backgroundRGB(theme.Dark().Bg)
	// Slash palette: the card rows must be opaque and free of transcript text.
	h.runes("/")
	lines := assertFullWidthClearedRows(t, rawScreen(h), width)
	first, last := -1, -1
	for i, l := range lines {
		plain := ansi.Strip(l)
		if first < 0 && strings.Contains(plain, "/ commands") {
			first = i
		}
		if first >= 0 && strings.Contains(plain, "↑/↓ select") {
			last = i
			break
		}
	}
	if first < 0 || last < first {
		t.Fatalf("slash palette card not found:\n%s", h.screen())
	}
	for i := first; i <= last; i++ {
		if strings.Contains(ansi.Strip(lines[i]), "UNDERLYING_SENTINEL") {
			t.Fatalf("slash palette row %d leaked transcript:\n%s", i, lines[i])
		}
		if !strings.Contains(lines[i], bg) {
			t.Fatalf("slash palette row %d lacks theme background:\n%s", i, lines[i])
		}
	}
	h.key("esc")
	h.key("backspace")

	// /theme picker modal: the card rows are opaque and free of transcript
	// text, while the session header above the card stays intact.
	h.runes("/theme")
	h.key("enter")
	lines = assertFullWidthClearedRows(t, rawScreen(h), width)
	if !strings.Contains(h.screen(), "Choose theme") {
		t.Fatalf("/theme picker did not open:\n%s", h.screen())
	}
	assertModalCardOpaque(t, lines, bg, "theme picker")
	h.key("esc")
	h.key("esc") // unfocus prompt
	// Help overlay clears the same card rows without wiping the header.
	h.key("?")
	lines = assertFullWidthClearedRows(t, rawScreen(h), width)
	assertModalCardOpaque(t, lines, bg, "help overlay")
}

func TestAppPickerShrinkAfterSlashPalette(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	seedSession(h, "s1", "shrink-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	seedAgentText(h, "s1", 1, "UNDERLYING_SENTINEL_SHRINK")
	bg := backgroundRGB(theme.Dark().Bg)

	openSlashThen := func(cmd, title string) {
		t.Helper()
		h.runes("/")
		if !strings.Contains(h.screen(), "/plan-view") {
			t.Fatalf("tall slash palette missing /plan-view:\n%s", h.screen())
		}
		h.runes(cmd)
		h.key("enter")
		screen := h.screen()
		if !strings.Contains(screen, title) {
			t.Fatalf("%s picker did not open:\n%s", title, screen)
		}
		for _, leftover := range []string{"/plan-view", "/usage", "/cost"} {
			if strings.Contains(screen, leftover) {
				t.Fatalf("%s picker still contains slash leftover %q:\n%s", title, leftover, screen)
			}
		}
		lines := assertFullWidthClearedRows(t, rawScreen(h), 120)
		if !strings.Contains(ansi.Strip(lines[0]), "shrink-session") {
			t.Fatalf("%s wiped session header row:\n%s", title, lines[0])
		}
		first, last := -1, -1
		for i, l := range lines {
			plain := ansi.Strip(l)
			if strings.Contains(plain, "╭") {
				first = i
			}
			if first >= 0 && strings.Contains(plain, "╰") {
				last = i
				break
			}
		}
		if first < 0 || last <= first {
			t.Fatalf("%s card not found:\n%s", title, strings.Join(lines, "\n"))
		}
		for i := first; i <= last; i++ {
			if strings.Contains(ansi.Strip(lines[i]), "UNDERLYING_SENTINEL") {
				t.Fatalf("%s card row %d leaked transcript:\n%s", title, i, lines[i])
			}
			if !strings.Contains(lines[i], bg) {
				t.Fatalf("%s card row %d lacks theme background:\n%s", title, i, lines[i])
			}
		}
		h.key("esc")
		h.m.SelectSession("s1")
	}

	openSlashThen("theme", "Choose theme")
}

func TestAppHelpOverlayHidesDashboardEmptyState(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	if !strings.Contains(h.screen(), "No active sessions") {
		t.Fatalf("empty dashboard missing empty-state:\n%s", h.screen())
	}
	h.key("?")
	screen := h.screen()
	if !strings.Contains(screen, "Keybindings") {
		t.Fatalf("help overlay did not open:\n%s", screen)
	}
	lines := strings.Split(screen, "\n")
	first, last := -1, -1
	for i, l := range lines {
		plain := ansi.Strip(l)
		if strings.Contains(plain, "╭") {
			first = i
		}
		if first >= 0 && strings.Contains(plain, "╰") {
			last = i
			break
		}
	}
	if first < 0 || last <= first {
		t.Fatalf("help card not found:\n%s", screen)
	}
	for i := first; i <= last; i++ {
		plain := ansi.Strip(lines[i])
		for _, leak := range []string{"No active sessions", "Press n to start", "type a task or press n"} {
			if strings.Contains(plain, leak) {
				t.Fatalf("help card row %d leaked dashboard text %q:\n%s", i, leak, plain)
			}
		}
	}
}

func TestAppStatusLineClearsDashboardComposer(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	const width = 100
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "status-session", "/tmp", "idle")
	if !strings.Contains(h.screen(), "type a task or press n") {
		t.Fatalf("dashboard composer hint missing before entering session:\n%s", h.screen())
	}
	h.selectDashboardRow("status-session")
	h.key("enter")
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("did not enter session view")
	}
	lines := assertFullWidthClearedRows(t, rawScreen(h), width)
	statusLine := lines[len(lines)-1]
	if strings.Contains(ansi.Strip(statusLine), "type a task or press n") {
		t.Fatalf("dashboard composer hint leaked into session status line:\n%s", statusLine)
	}
	if !strings.Contains(statusLine, backgroundRGB(theme.Dark().Bg)) {
		t.Fatalf("status line lacks theme background:\n%s", statusLine)
	}
}

func TestAppUserBubbleHidesRuntimeContext(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "user-bubble-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content": map[string]any{"type": "text", "text": "Please fix the auth middleware\n" +
				"<runtime-context>\nworkspace: /tmp\nmodel: fake/model\n</runtime-context>\n\n" +
				"## Skills\n\nCall `load_skill` when a skill's `when` matches the task.\n\n" +
				"- **fake** — injected skill\n  when: always\n  path: /tmp/fake"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	seedAgentText(h, "s1", 2, "acknowledged")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content": map[string]any{"type": "text", "text": "Show remaining work\n" +
				"<system-reminder>The local date has changed</system-reminder>\n\n" +
				"## Skills\n\nCall `load_skill` when a skill's `when` matches the task.\n\n" +
				"- **fake** — injected skill\n  when: always\n  path: /tmp/fake"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 3},
	})
	screen := h.screen()
	for _, want := range []string{"Please fix the auth middleware", "Show remaining work"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("user bubble missing %q:\n%s", want, screen)
		}
	}
	for _, hidden := range []string{"<runtime-context>", "<system-reminder>", "## Skills", "load_skill", "workspace: /tmp", "injected skill"} {
		if strings.Contains(screen, hidden) {
			t.Fatalf("user bubble leaked injected block %q:\n%s", hidden, screen)
		}
	}
}

func TestAppMarkdownHidesMarkers(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "markdown-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	seedAgentText(h, "s1", 1, "# Heading One\n## Heading Two\nUse `code` and **bold**\n- list item")
	screen := h.screen()
	for _, want := range []string{"Heading One", "Heading Two", "Use code and bold", "- list item"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("styled markdown missing %q:\n%s", want, screen)
		}
	}
	for _, hidden := range []string{"# Heading", "## Heading", "**", "`code`", "`bold`"} {
		if strings.Contains(screen, hidden) {
			t.Fatalf("markdown marker %q leaked:\n%s", hidden, screen)
		}
	}

	// Dashboard LastTurnSummary strips the same markers.
	row := map[string]any{
		"sessionId": "s2", "title": "summary-session", "cwd": "/tmp",
		"activity": "idle", "modelId": "fake/model",
		"lastTurnSummary":  "## **Finished** `auth` fix",
		"lastChangeUnixMs": h.clock.UnixMilli(),
	}
	h.rpc.mu.Lock()
	h.rpc.roster = append(h.rpc.roster, row)
	h.rpc.mu.Unlock()
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	h.key("esc") // unfocus prompt
	h.key("esc") // dashboard
	dash := h.screen()
	if !strings.Contains(dash, "Finished auth fix") {
		t.Fatalf("dashboard LastTurnSummary did not strip markdown:\n%s", dash)
	}
	if strings.Contains(dash, "**Finished**") || strings.Contains(dash, "`auth`") {
		t.Fatalf("dashboard LastTurnSummary leaked markdown markers:\n%s", dash)
	}
}
