package app_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func notifyUserText(h *harness, sid, text string, seq int) {
	h.t.Helper()
	h.notify("session/update", map[string]any{
		"sessionId": sid,
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content":       map[string]any{"type": "text", "text": text},
		},
		"_meta": map[string]any{"com.wonderful/seq": seq},
	})
}

func seedToolCard(h *harness, sid string, seq int) {
	h.t.Helper()
	h.notify("session/update", map[string]any{
		"sessionId": sid,
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc-focus",
			"title":         "edit main.go",
			"status":        "completed",
			"content": []any{
				map[string]any{"type": "diff", "path": "main.go", "oldText": "old line\n", "newText": "new line\n"},
			},
		},
		"_meta": map[string]any{"com.wonderful/seq": seq},
	})
}

// seedTurnTranscript builds three user turns (lines 0, 25, 50) separated by
// 24-line assistant replies so ±5-line jumps are visibly wrong.
func seedTurnTranscript(h *harness, sid string) {
	h.t.Helper()
	pad := func(prefix string) string {
		lines := make([]string, 24)
		for i := range lines {
			lines[i] = fmt.Sprintf("%s_LINE_%02d", prefix, i+1)
		}
		return strings.Join(lines, "\n")
	}
	notifyUserText(h, sid, "USER_TURN_ONE", 1)
	notifyText(h, sid, pad("A1"), 2)
	notifyUserText(h, sid, "USER_TURN_TWO", 3)
	notifyText(h, sid, pad("A2"), 4)
	notifyUserText(h, sid, "USER_TURN_THREE", 5)
	notifyText(h, sid, pad("A3"), 6)
}

func firstViewportLine(t *testing.T, h *harness) string {
	t.Helper()
	lines := strings.Split(h.screen(), "\n")
	if len(lines) < 3 {
		t.Fatalf("screen too short:\n%s", h.screen())
	}
	// Header occupies rows 0-1; a breathing row may sit under the rule.
	for i := 2; i < len(lines)-1; i++ {
		if strings.TrimSpace(lines[i]) != "" {
			return lines[i]
		}
	}
	return lines[2]
}

func TestAppTabTogglesPromptAndScrollbackFocus(t *testing.T) {
	for _, vimMode := range []bool{false, true} {
		h := newHarness(t, nil)
		if vimMode {
			h.writeConfig("[ui]\nvim_mode = true\n")
			h.rebuild()
		}
		h.ready()
		seedSession(h, "s1", "focus-session", "/tmp", "idle")
		seedTranscript(h, "s1", 60)
		seedToolCard(h, "s1", 99)
		h.m.SelectSession("s1")

		expanded := func() bool {
			for _, e := range h.m.State().Sessions["s1"].Entries {
				if e.Kind == reducer.EntryToolCall && e.Expanded {
					return true
				}
			}
			return false
		}
		if expanded() {
			t.Fatalf("vim=%v: tool card initially expanded", vimMode)
		}
		h.runes("keep draft")
		if !h.m.PromptFocused() {
			t.Fatalf("vim=%v: SelectSession did not focus prompt", vimMode)
		}

		h.key("esc")
		if h.m.PromptFocused() {
			t.Fatalf("vim=%v: Esc did not unfocus prompt", vimMode)
		}
		// Simple-mode Tab used to expand the last tool card; 0850 toggles focus.
		h.key("tab")
		if !h.m.PromptFocused() {
			t.Fatalf("vim=%v: Tab from scrollback did not focus prompt", vimMode)
		}
		if expanded() {
			t.Fatalf("vim=%v: Tab expanded the last tool card", vimMode)
		}
		if got := h.m.State().Sessions["s1"].Draft; got != "keep draft" {
			t.Fatalf("vim=%v: Tab altered draft = %q", vimMode, got)
		}
		h.key("tab")
		if h.m.PromptFocused() {
			t.Fatalf("vim=%v: Tab from prompt did not focus scrollback", vimMode)
		}
		if expanded() {
			t.Fatalf("vim=%v: Tab expanded the last tool card on second press", vimMode)
		}
		h.key("tab")
		if !h.m.PromptFocused() {
			t.Fatalf("vim=%v: third Tab did not return focus to prompt", vimMode)
		}
		// Enter in scrollback keeps the tool-card expansion affordance.
		h.key("esc")
		h.key("enter")
		if !expanded() {
			t.Fatalf("vim=%v: Enter in scrollback did not expand last tool card", vimMode)
		}
		_ = h.m.Close()
	}
}

func TestAppShiftArrowJumpsUserTurns(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "turn-nav-session", "/tmp", "idle")
	seedTurnTranscript(h, "s1")
	h.m.SelectSession("s1")
	h.key("esc") // CtxScrollback

	shift := func(code rune) {
		keyPress(h, tea.KeyPressMsg{Code: code, Mod: tea.ModShift})
	}
	if !h.m.FollowTail() {
		t.Fatal("expected initial followTail")
	}
	// From the tail, Shift+Up lands on USER_TURN_THREE's turn start, then the
	// previous turn, with exact layout-index coordinates (inter-entry gaps included).
	shift(tea.KeyUp)
	firstTop := h.m.ScrollTop()
	if line := firstViewportLine(t, h); !strings.Contains(line, "USER_TURN_THREE") {
		t.Fatalf("first Shift+Up viewport top = %q, want USER_TURN_THREE", line)
	}
	shift(tea.KeyUp)
	secondTop := h.m.ScrollTop()
	if secondTop >= firstTop || firstTop <= 0 {
		t.Fatalf("Shift+Up did not move to an earlier turn: first=%d second=%d", firstTop, secondTop)
	}
	if line := firstViewportLine(t, h); !strings.Contains(line, "USER_TURN_TWO") {
		t.Fatalf("second Shift+Up viewport top = %q, want USER_TURN_TWO", line)
	}
	shift(tea.KeyUp)
	if got := h.m.ScrollTop(); got != 0 {
		t.Fatalf("third Shift+Up scrollTop = %d, want 0", got)
	}
	if line := firstViewportLine(t, h); !strings.Contains(line, "USER_TURN_ONE") {
		t.Fatalf("third Shift+Up viewport top = %q, want USER_TURN_ONE", line)
	}
	firstDown := -1
	for range 3 {
		prev := h.m.ScrollTop()
		shift(tea.KeyDown)
		got := h.m.ScrollTop()
		if got <= prev && !h.m.FollowTail() {
			t.Fatalf("Shift+Down did not advance toward tail: prev=%d got=%d", prev, got)
		}
		if h.m.FollowTail() {
			break
		}
		firstDown = got
	}
	_ = firstDown
	if !h.m.FollowTail() {
		t.Fatal("Shift+Down sequence did not reach tail follow")
	}
	_ = h.m.Close()

	// Vim H/L follow the same real-turn path.
	h2 := newHarness(t, nil)
	h2.writeConfig("[ui]\nvim_mode = true\n")
	h2.rebuild()
	h2.ready()
	seedSession(h2, "s1", "vim-turn-nav", "/tmp", "idle")
	seedTurnTranscript(h2, "s1")
	h2.m.SelectSession("s1")
	h2.key("esc")
	h2.key("H")
	if got := h2.m.ScrollTop(); got != firstTop {
		t.Fatalf("Vim H scrollTop = %d, want turn start %d", got, firstTop)
	}
	h2.key("H")
	secondH := h2.m.ScrollTop()
	if secondH >= h2.m.ScrollTop() && secondH >= firstTop {
		t.Fatalf("second Vim H did not move up: %d", secondH)
	}
	h2.key("H")
	if got := h2.m.ScrollTop(); got != 0 {
		t.Fatalf("third Vim H scrollTop = %d, want 0", got)
	}
	h2.key("L")
	if got := h2.m.ScrollTop(); got <= 0 {
		t.Fatalf("Vim L scrollTop = %d, want > 0", got)
	}
}

func TestAppHalfPageAndPromptPageScroll(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "half-page-session", "/tmp", "idle")
	seedTranscript(h, "s1", 60)
	h.m.SelectSession("s1")
	h.runes("draft to keep")

	// Prompt Ctrl+U still clears the draft (0828 contract).
	keyPress(h, ctrlRune('u'))
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("prompt Ctrl+U left draft = %q", got)
	}
	h.runes("draft to keep")

	// Prompt-focused PgUp/PgDn scroll the transcript without touching the draft.
	h.key("pgup")
	upTop := h.m.ScrollTop()
	if !strings.Contains(h.screen(), "↑ Scrolled") || upTop <= 0 {
		t.Fatalf("prompt PgUp did not scroll one page up from tail: top=%d", upTop)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "draft to keep" {
		t.Fatalf("prompt PgUp altered draft = %q", got)
	}
	if !h.m.PromptFocused() {
		t.Fatal("prompt PgUp changed focus")
	}
	h.key("pgdown")
	downTop := h.m.ScrollTop()
	if delta := downTop - upTop; delta < 20 || delta > 30 {
		t.Fatalf("prompt PgDown delta = %d, want one page (~27)", delta)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "draft to keep" {
		t.Fatalf("prompt PgDown altered draft = %q", got)
	}

	// Scrollback Ctrl+U / Ctrl+D move by half a page and preserve the draft.
	h.key("esc")
	if h.m.PromptFocused() {
		t.Fatal("Esc did not switch to scrollback")
	}
	h.key("end") // anchor at tail so half-page scroll has room in both directions
	if !h.m.FollowTail() {
		t.Fatal("End did not restore followTail")
	}
	start := h.m.ScrollTop()
	keyPress(h, ctrlRune('u'))
	halfTop := h.m.ScrollTop()
	half := start - halfTop
	if half < 10 || half > 15 {
		t.Fatalf("scrollback Ctrl+U delta = %d, want half page (~13)", half)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "draft to keep" {
		t.Fatalf("scrollback Ctrl+U altered draft = %q", got)
	}
	keyPress(h, ctrlRune('d'))
	if got, want := h.m.ScrollTop(), halfTop+half; got != want {
		t.Fatalf("scrollback Ctrl+D scrollTop = %d, want %d", got, want)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "draft to keep" {
		t.Fatalf("scrollback Ctrl+D altered draft = %q", got)
	}
}

func TestAppCtrlBackslashReturnsToDashboard(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "dash-return", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("draft preserved")
	keyPress(h, ctrlRune('\\'))
	if got := h.m.State().View; got != reducer.ViewDashboard {
		t.Fatalf("session Ctrl+\\ view = %v, want Dashboard", got)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "draft preserved" {
		t.Fatalf("Ctrl+\\ altered draft = %q", got)
	}
	if h.m.PromptFocused() {
		t.Fatal("Ctrl+\\ left prompt focused")
	}

	// Also works from scrollback focus.
	h.m.SelectSession("s1")
	h.key("esc")
	keyPress(h, ctrlRune('\\'))
	if got := h.m.State().View; got != reducer.ViewDashboard {
		t.Fatalf("scrollback Ctrl+\\ view = %v, want Dashboard", got)
	}
}
