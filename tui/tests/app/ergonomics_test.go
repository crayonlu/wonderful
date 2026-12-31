package app_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func TestAppMouseWheelScrollsTranscriptAndDashboard(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	if h.m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("MouseMode = %v, want MouseModeCellMotion", h.m.View().MouseMode)
	}
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	seedSession(h, "s1", "scroll-session", "/tmp", "idle")
	seedTranscript(h, "s1", 60)
	h.m.SelectSession("s1")

	wheelUp := tea.MouseWheelMsg{Button: tea.MouseWheelUp}
	wheelDown := tea.MouseWheelMsg{Button: tea.MouseWheelDown}

	h.m.Update(wheelUp)
	screen := h.screen()
	if !strings.Contains(screen, "↑ Scrolled · End to follow") {
		t.Fatalf("wheel up did not detach from followTail:\n%s", screen)
	}
	if strings.Contains(screen, "scroll-line-060") || !strings.Contains(screen, "scroll-line-043") {
		t.Fatalf("wheel up did not scroll up 3 lines from the tail:\n%s", screen)
	}
	for range 30 {
		h.m.Update(wheelDown)
	}
	screen = h.screen()
	if !strings.Contains(screen, "scroll-line-060") || strings.Contains(screen, "↑ Scrolled") {
		t.Fatalf("wheel down did not restore followTail at bottom:\n%s", screen)
	}

	// Dashboard wheel moves the selection up/down.
	h.key("esc")
	h.key("esc")
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("Esc did not return to dashboard: %v", h.m.State().View)
	}
	seedThreeSessions(h)
	h.key("esc") // reset selection to -1 for a clean starting point
	h.m.Update(wheelDown)
	if !strings.Contains(h.screen(), "▌ gamma-session") {
		t.Fatalf("wheel down did not select the first dashboard row:\n%s", h.screen())
	}
	h.m.Update(wheelDown)
	if !strings.Contains(h.screen(), "▌ alpha-session") {
		t.Fatalf("wheel down did not move selection down:\n%s", h.screen())
	}
	h.m.Update(wheelUp)
	if !strings.Contains(h.screen(), "▌ gamma-session") {
		t.Fatalf("wheel up did not move selection back up:\n%s", h.screen())
	}
}

func TestAppBracketedPasteCollapsesDisplayAndSubmitsFullText(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "paste-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	lines := make([]string, 15)
	for i := range lines {
		lines[i] = fmt.Sprintf("line-%02d", i+1)
	}
	paste := strings.Join(lines, "\r\n")
	h.m.Update(tea.PasteMsg{Content: paste})

	want := strings.Join(lines, "\n")
	if got := h.m.State().Sessions["s1"].Draft; got != want {
		t.Fatalf("pasted draft = %q, want %q", got, want)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("paste triggered prompt submission: %+v", h.rpc.callsOf("session/prompt"))
	}
	screen := h.screen()
	if !strings.Contains(screen, "[Pasted 15 lines]") || strings.Contains(screen, "line-01") {
		t.Fatalf("paste display not collapsed:\n%s", screen)
	}
	h.key("enter")
	prompts := h.rpc.callsOf("session/prompt")
	if len(prompts) != 1 {
		t.Fatalf("expected 1 prompt after Enter, got %d", len(prompts))
	}
	text := prompts[0].Params["prompt"].([]any)[0].(map[string]any)["text"].(string)
	if text != want {
		t.Fatalf("submitted prompt = %q, want full 15 lines", text)
	}
}

func TestAppCtrlCSafeEscalationAndTimeout(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "ctrlc-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	quitMsg := tea.QuitMsg{}
	// 1. Help overlay closes without quitting.
	h.key("?")
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd != nil && cmd() == quitMsg {
		t.Fatal("Ctrl+C quit while help overlay was open")
	}
	if strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("Ctrl+C did not close help:\n%s", h.screen())
	}
	// Palette closes without quitting.
	h.runes("/st")
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd != nil && cmd() == quitMsg {
		t.Fatal("Ctrl+C quit while palette was open")
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "/st" {
		t.Fatalf("closing palette cleared draft: %q", got)
	}
	// Permission/plan modal cancels via its Esc path without quitting.
	h.notify("_com.wonderful/session/plan_review", map[string]any{
		"sessionId": "s1", "interactionId": "i1", "planText": "plan body",
	})
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd != nil && cmd() == quitMsg {
		t.Fatal("Ctrl+C quit while plan modal was open")
	}
	if !strings.Contains(h.screen(), "Quit plan mode") {
		t.Fatalf("Ctrl+C did not follow plan modal Esc path:\n%s", h.screen())
	}
	h.key("enter") // dismiss plan modal via Quit plan mode
	for range len("/st") {
		h.key("backspace")
	}

	// 2. Draft is cleared and arms the confirmation window.
	h.runes("keep me")
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd != nil && cmd() == quitMsg {
		t.Fatal("Ctrl+C quit with a non-empty draft")
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("draft not cleared: %q", got)
	}
	if !strings.Contains(h.screen(), "Draft cleared · Press Ctrl+C again to quit") {
		t.Fatalf("draft-cleared notice missing:\n%s", h.screen())
	}
	// Second Ctrl+C inside 1.5s quits.
	h.clock = h.clock.Add(500 * 1e6)
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd == nil || cmd() != quitMsg {
		t.Fatal("second Ctrl+C inside 1.5s did not quit")
	}

	// 3. Clean state: first Ctrl+C arms, timeout resets, subsequent single Ctrl+C
	// must not quit; a second within the window does.
	h.rebuild()
	h.ready()
	seedSession(h, "s2", "idle-session", "/tmp", "idle")
	h.m.SelectSession("s2")
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd != nil && cmd() == quitMsg {
		t.Fatal("single Ctrl+C quit from clean idle state")
	}
	if !strings.Contains(h.screen(), "Press Ctrl+C again to quit") {
		t.Fatalf("confirmation notice missing:\n%s", h.screen())
	}
	h.clock = h.clock.Add(2 * 1e9) // past 1.5s
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd != nil && cmd() == quitMsg {
		t.Fatal("expired Ctrl+C window still quit")
	}
	if !strings.Contains(h.screen(), "Press Ctrl+C again to quit") {
		t.Fatalf("expired window did not re-arm notice:\n%s", h.screen())
	}
	h.clock = h.clock.Add(1 * 1e9) // inside fresh 1.5s
	if cmd := h.m.ApplyKey(ctrlRune('c')); cmd == nil || cmd() != quitMsg {
		t.Fatal("double Ctrl+C inside fresh window did not quit")
	}
}
