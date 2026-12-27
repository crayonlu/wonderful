package app_test

import (
	"strings"
	"testing"
)

func TestAppWorkingSubmitSteersLiveTurn(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "live-session", "/tmp", "working")
	h.m.SelectSession("s1")

	if !strings.Contains(h.screen(), "Type to steer live turn… (Enter steer · Ctrl+J follow-up · Ctrl+X interrupt)") {
		t.Fatalf("working placeholder missing:\n%s", h.screen())
	}
	h.runes("change direction")
	h.key("enter")

	steers := h.rpc.callsOf("_com.wonderful/session/steer")
	if len(steers) != 1 {
		t.Fatalf("expected 1 steer call, got %d: %+v", len(steers), steers)
	}
	if steers[0].Params["sessionId"] != "s1" || steers[0].Params["text"] != "change direction" {
		t.Fatalf("steer params = %+v", steers[0].Params)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("working Enter leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
	if !strings.Contains(h.screen(), "steer: change direction") {
		t.Fatalf("steer notice missing from transcript:\n%s", h.screen())
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("draft not cleared: %q", got)
	}
	h.key("up")
	if got := h.m.State().Sessions["s1"].Draft; got != "change direction" {
		t.Fatalf("steer text not recorded in history: %q", got)
	}

	// Child subagent sessions are read-only: never steer/prompt/follow_up.
	h2 := newHarness(t, nil)
	h2.ready()
	seedSession(h2, "p1", "parent", "/tmp", "working")
	announceSubagent(h2, "p1", "c1", "child-worker", "running", false, 1)
	h2.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{map[string]any{
		"sessionId": "c1", "activity": "working",
	}}})
	h2.m.SelectSession("c1")
	h2.runes("should not steer")
	h2.key("enter")
	keyPress(h2, ctrlRune('j'))
	if h2.rpc.callCount("session/prompt") != 0 || h2.rpc.callCount("_com.wonderful/session/steer") != 0 ||
		h2.rpc.callCount("_com.wonderful/session/follow_up") != 0 {
		t.Fatalf("child session leaked control calls: %+v", h2.rpc.callsOf("session/prompt"))
	}
}

func TestAppWorkingCtrlJQueuesFollowUpWithBadge(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "live-session", "/tmp", "working")
	h.m.SelectSession("s1")

	h.runes("follow up task")
	keyPress(h, ctrlRune('j'))
	follows := h.rpc.callsOf("_com.wonderful/session/follow_up")
	if len(follows) != 1 || follows[0].Params["sessionId"] != "s1" || follows[0].Params["text"] != "follow up task" {
		t.Fatalf("follow_up call = %+v", follows)
	}
	if !strings.Contains(h.screen(), "↳ queued follow-up (1): follow up task") {
		t.Fatalf("queued follow-up badge missing:\n%s", h.screen())
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("draft not cleared after Ctrl+J: %q", got)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("Ctrl+J leaked to session/prompt")
	}

	// /followup <text> fallback also queues a follow-up.
	h.runes("/followup second task")
	h.key("enter")
	follows = h.rpc.callsOf("_com.wonderful/session/follow_up")
	if len(follows) != 2 || follows[1].Params["text"] != "second task" {
		t.Fatalf("/followup call = %+v", follows)
	}
	if !strings.Contains(h.screen(), "↳ queued follow-up (2): second task") {
		t.Fatalf("second queued follow-up badge missing:\n%s", h.screen())
	}

	// Returning to idle clears the queued badge automatically.
	seedSession(h, "s1", "live-session", "/tmp", "idle")
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{map[string]any{
		"sessionId": "s1", "title": "live-session", "cwd": "/tmp",
		"activity": "idle", "modelId": "fake/model",
	}}})
	if strings.Contains(h.screen(), "queued follow-up") {
		t.Fatalf("queued follow-up badge persisted after idle:\n%s", h.screen())
	}
}

func TestAppWorkingCtrlXInterruptsParentSession(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "live-session", "/tmp", "working")
	h.m.SelectSession("s1")

	keyPress(h, ctrlRune('x'))
	cancels := h.rpc.callsOf("session/cancel")
	if len(cancels) != 1 || cancels[0].Params["sessionId"] != "s1" {
		t.Fatalf("Ctrl+X did not cancel working parent: %+v", cancels)
	}
	if !strings.Contains(h.screen(), "Interrupting turn…") {
		t.Fatalf("interruption notice missing:\n%s", h.screen())
	}

	// Also works from CtxScrollback (after Esc unfocuses the prompt).
	h.key("esc")
	keyPress(h, ctrlRune('x'))
	if got := h.rpc.callCount("session/cancel"); got != 2 {
		t.Fatalf("scrollback Ctrl+X did not cancel: count=%d", got)
	}

	// Child subagent cancel remains capability-gated and never shows the parent notice.
	h2 := newHarness(t, nil)
	h2.ready()
	seedSession(h2, "p1", "parent", "/tmp", "idle")
	announceSubagent(h2, "p1", "c1", "no-cancel-child", "running", false, 1)
	h2.m.SelectSession("p1")
	h2.key("down")
	h2.key("enter")
	keyPress(h2, ctrlRune('x'))
	if h2.rpc.callCount("session/cancel") != 0 || strings.Contains(h2.screen(), "Interrupting turn…") {
		t.Fatalf("child without cancel capability was cancelled or showed parent notice:\n%s", h2.screen())
	}
}

func TestAppWorkingSlashDoesNotSteer(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("WF_THEME", "wonderful-night")
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "live-session", "/tmp", "working")
	h.m.SelectSession("s1")

	h.runes("/status")
	h.key("enter")
	if len(h.rpc.opCalls("context.status")) != 1 {
		t.Fatalf("/status was not routed to op/call: %+v", h.rpc.callsOf("_com.wonderful/op/call"))
	}
	h.runes("/theme")
	h.key("enter")
	if h.rpc.callCount("_com.wonderful/session/steer") != 0 {
		t.Fatalf("slash command leaked to steer: %+v", h.rpc.callsOf("_com.wonderful/session/steer"))
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("slash command leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
	h.key("down")
	h.key("enter")
	if !strings.Contains(h.screen(), "wonderful-day") {
		t.Fatalf("/theme did not resolve while working:\n%s", h.screen())
	}
	if !strings.Contains(h.screen(), "Type to steer live turn…") {
		t.Fatalf("working placeholder lost after slash commands:\n%s", h.screen())
	}
}
