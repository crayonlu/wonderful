package app_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func seedTranscript(h *harness, sid string, n int) {
	h.t.Helper()
	for i := 1; i <= n; i++ {
		h.notify("session/update", map[string]any{
			"sessionId": sid,
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": fmt.Sprintf("scroll-line-%03d\n", i)},
			},
			"_meta": map[string]any{"com.wonderful/seq": i},
		})
	}
}

func TestAppPromptKeymapInsertVimLettersAndCJK(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "keys", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("j/k/h/l/i中文测试")
	if got := h.m.State().Sessions["s1"].Draft; got != "j/k/h/l/i中文测试" {
		t.Fatalf("CtxPrompt draft = %q, want literal j/k/h/l/i中文测试", got)
	}
	h.key("enter")
	prompts := h.rpc.callsOf("session/prompt")
	if len(prompts) != 1 {
		t.Fatalf("expected 1 prompt, got %d", len(prompts))
	}
	text := prompts[0].Params["prompt"].([]any)[0].(map[string]any)["text"].(string)
	if text != "j/k/h/l/i中文测试" {
		t.Fatalf("CJK prompt = %q", text)
	}

	// Up/Down navigate per-session prompt history.
	h.key("up")
	if got := h.m.State().Sessions["s1"].Draft; got != "j/k/h/l/i中文测试" {
		t.Fatalf("HistoryPrev draft = %q", got)
	}
	h.key("down")
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("HistoryNext draft = %q, want empty", got)
	}
}

func TestAppScrollbackSimpleKeymap(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "keymap", "/tmp", "idle")
	seedTranscript(h, "s1", 60)
	h.m.SelectSession("s1")

	// Esc unfocuses prompt to CtxScrollback without clearing the draft.
	h.runes("草稿保留")
	h.key("esc")
	if got := h.m.State().Sessions["s1"].Draft; got != "草稿保留" {
		t.Fatalf("Esc cleared draft: %q", got)
	}
	// Simple mode: printable j focuses prompt and inserts j.
	h.key("j")
	if got := h.m.State().Sessions["s1"].Draft; got != "草稿保留j" {
		t.Fatalf("Simple printable rune did not focus+insert: %q", got)
	}
	h.key("esc")
	h.key("esc") // second Esc returns to dashboard, never clears draft
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("second Esc did not return to dashboard: %v", h.m.State().View)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "草稿保留j" {
		t.Fatalf("Esc ladder cleared draft: %q", got)
	}
}

func TestAppScrollbackVimKeymap(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "vim-keymap", "/tmp", "idle")
	seedTranscript(h, "s1", 60)
	h.m.SelectSession("s1")

	h.runes("/vim-mode")
	h.key("enter")
	if !strings.Contains(h.screen(), "[VIM]") {
		t.Fatalf("VIM badge missing:\n%s", h.screen())
	}
	h.key("esc") // CtxScrollback
	h.key("j")   // scroll down, not insert
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("Vim j inserted into draft: %q", got)
	}
	h.key("k")
	h.key("i") // focus prompt
	h.runes("vim-text")
	if got := h.m.State().Sessions["s1"].Draft; got != "vim-text" {
		t.Fatalf("Vim i did not focus prompt: %q", got)
	}
}

func TestAppUIConfigStatuslineAndTurnTimer(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig(`[ui]
theme = "tokyo-night"
vim_mode = true
status_line = ["session-name", "turn-timer", "cwd"]
`)
	h.rebuild()
	h.ready()
	row := map[string]any{
		"sessionId": "s1", "title": "working-session", "cwd": "/tmp/work",
		"activity": "working", "modelId": "fake/model", "lastChangeUnixMs": h.clock.UnixMilli(),
	}
	h.rpc.mu.Lock()
	h.rpc.roster = append(h.rpc.roster, row)
	h.rpc.mu.Unlock()
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})

	h.clock = h.clock.Add(7 * time.Second)
	h.m.ApplyStatus(client.StatusEvent{State: client.ConnReady, Generation: 1})
	// Configured status_line items render in session view; the dashboard footer
	// shows navigation hints instead.
	h.m.SelectSession("s1")
	screen := h.screen()
	for _, want := range []string{"[VIM]", "tokyo-night", "working-session", "7s", "work"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("configured statusline missing %q:\n%s", want, screen)
		}
	}
	// 0854 shows the model on the composer's bottom edge regardless of the
	// configured status_line items, so check the status row itself here.
	lines := strings.Split(screen, "\n")
	statusLine := lines[len(lines)-2]
	if strings.Contains(statusLine, "fake/model") || strings.Contains(statusLine, "0% ctx") {
		t.Fatalf("configured status_line items not honoured:\n%s", statusLine)
	}
	// Transition to idle removes the timer.
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{map[string]any{
		"sessionId": "s1", "title": "working-session", "cwd": "/tmp/work",
		"activity": "idle", "modelId": "fake/model",
	}}})
	if strings.Contains(h.screen(), "7s") {
		t.Fatalf("turn timer persisted after session became idle:\n%s", h.screen())
	}
}

func TestAppConnectionBadgesPreserved(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.ApplyStatus(client.StatusEvent{State: client.ConnReconnecting, Generation: 1})
	if !strings.Contains(h.screen(), "[reconnecting…]") {
		t.Fatalf("reconnecting badge missing:\n%s", h.screen())
	}
	h.m.ApplyStatus(client.StatusEvent{State: client.ConnClosed, Generation: 1})
	if !strings.Contains(h.screen(), "[offline]") {
		t.Fatalf("offline badge missing:\n%s", h.screen())
	}
}
