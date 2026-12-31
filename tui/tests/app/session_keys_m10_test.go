package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestEmptyBangEntersShellMode(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "shell-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.key("!")
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("shell mode inserted bang into draft: %q", got)
	}
	if !strings.Contains(h.screen(), "Shell") {
		t.Fatalf("shell placeholder missing:\n%s", h.screen())
	}

	h.key("esc")
	if strings.Contains(h.screen(), "Run a shell command") {
		t.Fatalf("Esc did not leave shell mode:\n%s", h.screen())
	}

	h.key("!")
	h.runes("ls -la")
	h.key("enter")
	prompts := h.rpc.callsOf("session/prompt")
	if len(prompts) != 1 {
		t.Fatalf("expected 1 prompt, got %d", len(prompts))
	}
	text := prompts[0].Params["prompt"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "ls -la") {
		t.Fatalf("shell prompt = %q, want command text", text)
	}

	h.runes("hello!")
	if got := h.m.State().Sessions["s1"].Draft; got != "hello!" {
		t.Fatalf("non-empty bang should stay literal: %q", got)
	}
}

func TestScrollbackVOpensBlockViewer(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "viewer-session", "/tmp", "idle")
	notifyText(h, "s1", "VIEWER_BLOCK_TEXT_OK long assistant reply for fullscreen reading", 1)
	h.m.SelectSession("s1")

	h.key("tab")
	h.key("v")
	screen := h.screen()
	if !strings.Contains(screen, "VIEWER_BLOCK_TEXT_OK") {
		t.Fatalf("block viewer missing assistant text:\n%s", screen)
	}
	if !strings.Contains(screen, "Block") && strings.Contains(screen, "Ask wonderful") {
		t.Fatalf("viewer neither titled Block nor hid composer placeholder:\n%s", screen)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("v leaked to session/prompt")
	}
	h.key("x")
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("viewer key wrote draft: %q", got)
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Block") && !strings.Contains(h.screen(), "Ask wonderful") &&
		!strings.Contains(h.screen(), "Type to reply") {
		t.Fatalf("Esc did not close block viewer:\n%s", h.screen())
	}

	seedToolCard(h, "s1", 2)
	h.key("enter")
	expanded := false
	for _, e := range h.m.State().Sessions["s1"].Entries {
		if e.ToolCallID == "tc-focus" && e.Expanded {
			expanded = true
		}
	}
	if !expanded {
		t.Fatal("Enter no longer toggles the last tool card")
	}
}

func TestCtrlSemicolonOpensQueuePane(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "queue-session", "/tmp", "working")
	h.m.SelectSession("s1")

	h.runes("QUEUE_ITEM_ONE")
	keyPress(h, ctrlRune('j'))
	h.runes("QUEUE_ITEM_TWO")
	keyPress(h, ctrlRune('j'))

	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: ';', Text: ";", Mod: tea.ModCtrl}))
	screen := h.screen()
	if !strings.Contains(screen, "QUEUE_ITEM_ONE") || !strings.Contains(screen, "QUEUE_ITEM_TWO") {
		t.Fatalf("queue pane missing items:\n%s", screen)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("Ctrl+; leaked to session/prompt")
	}

	h.key("esc")
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: '\'', Text: "'", Mod: tea.ModCtrl}))
	if !strings.Contains(h.screen(), "QUEUE_ITEM_ONE") {
		t.Fatalf("Ctrl+' did not open queue pane:\n%s", h.screen())
	}
}

func TestCtrlTOpensTodosPane(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "todos-session", "/tmp", "idle")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "plan",
			"entries": []any{
				map[string]any{"content": "TODO_PLAN_STEP", "status": "in_progress", "priority": "high"},
			},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.m.SelectSession("s1")

	h.key("ctrl+t")
	screen := h.screen()
	if !strings.Contains(screen, "TODO_PLAN_STEP") {
		t.Fatalf("todos pane missing plan text:\n%s", screen)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("Ctrl+T leaked to session/prompt")
	}
	h.key("esc")
}

func TestVimRTogglesRawMarkdown(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "raw-md-session", "/tmp", "idle")
	notifyText(h, "s1", "reply with **bold** markers", 1)
	h.m.SelectSession("s1")

	h.key("esc")
	h.key("r")
	if got := h.m.State().Sessions["s1"].Draft; got != "r" {
		t.Fatalf("simple mode r did not insert: %q", got)
	}

	h2 := newHarness(t, nil)
	h2.ready()
	seedSession(h2, "s1", "raw-md-vim", "/tmp", "idle")
	notifyText(h2, "s1", "reply with **bold** markers", 1)
	h2.m.SelectSession("s1")
	h2.runes("/vim-mode")
	h2.key("enter")
	h2.key("esc")
	h2.key("r")
	if !strings.Contains(h2.screen(), "**bold**") {
		t.Fatalf("vim scrollback r did not show raw markdown:\n%s", h2.screen())
	}
	if got := h2.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("vim r inserted into draft: %q", got)
	}
}

func TestShiftTabEntersPlanMode(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "plan-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.key("shift+tab")
	calls := h.rpc.opCalls("plan.enter")
	if len(calls) != 1 {
		t.Fatalf("expected 1 plan.enter call, got %d", len(calls))
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("Shift+Tab leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("Shift+Tab wrote draft: %q", got)
	}
}
