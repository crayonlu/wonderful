package app_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func notifyText(h *harness, sid, text string, seq int) {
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

func TestAppCtrlOTogglesAllToolAndThinkingCards(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "tools-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc1",
			"title":         "edit main.go",
			"status":        "completed",
			"content": []any{
				map[string]any{"type": "diff", "path": "main.go", "oldText": "old line\n", "newText": "new line\n"},
			},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]any{"type": "text", "text": "thinking about refactor"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})

	expandedCount := func() (int, int) {
		n, on := 0, 0
		for _, e := range h.m.State().Sessions["s1"].Entries {
			if e.Kind == reducer.EntryToolCall || e.Kind == reducer.EntryThinking {
				n++
				if e.Expanded {
					on++
				}
			}
		}
		return on, n
	}
	if on, n := expandedCount(); n != 2 || on != 0 {
		t.Fatalf("initial expanded = %d/%d, want 0/2", on, n)
	}

	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl | tea.ModShift}))
	if on, n := expandedCount(); n != 2 || on != 2 {
		t.Fatalf("Ctrl+O did not expand all cards: %d/%d", on, n)
	}
	screen := h.screen()
	for _, want := range []string{"Expanded all tool cards", "main.go  +1 -1", "+ new line", "- old line"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("expanded view missing %q:\n%s", want, screen)
		}
	}

	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl | tea.ModShift}))
	if on, n := expandedCount(); n != 2 || on != 0 {
		t.Fatalf("second Ctrl+O did not collapse all cards: %d/%d", on, n)
	}
	if !strings.Contains(h.screen(), "Collapsed all tool cards") {
		t.Fatalf("collapse notice missing:\n%s", h.screen())
	}
	if strings.Contains(h.screen(), "+ new line") {
		t.Fatalf("inline diff still rendered after collapse:\n%s", h.screen())
	}

	// Pure reducer invariant: Reduce never mutates the input UiState.
	st := reducer.NewState()
	st.Sessions["s1"] = &reducer.SessionModel{
		SessionID: "s1",
		Entries: []reducer.Entry{
			{Kind: reducer.EntryToolCall, ToolCallID: "tc1"},
			{Kind: reducer.EntryThinking, Text: "thought"},
		},
	}
	next, _ := reducer.Reduce(st, reducer.SetAllExpandedMsg{SessionID: "s1", Expanded: true})
	if !next.Sessions["s1"].Entries[0].Expanded || !next.Sessions["s1"].Entries[1].Expanded {
		t.Fatal("SetAllExpandedMsg did not expand entries")
	}
	if st.Sessions["s1"].Entries[0].Expanded || st.Sessions["s1"].Entries[1].Expanded {
		t.Fatal("SetAllExpandedMsg mutated the input state")
	}
}

func TestAppCtrlFSearchFindsAndJumpsMatches(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	seedSession(h, "s1", "search-session", "/tmp", "idle")
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		switch i {
		case 5:
			b.WriteString("ERROR_ALPHA\n")
		case 50:
			b.WriteString("ERROR_BETA\n")
		default:
			fmt.Fprintf(&b, "line-%03d\n", i)
		}
	}
	notifyText(h, "s1", b.String(), 1)
	h.m.SelectSession("s1")

	h.m.RunCmd(h.m.ApplyKey(ctrlRune('f')))
	if !strings.Contains(h.screen(), "Find: ▏  0/0") ||
		!strings.Contains(h.screen(), "Enter next · Shift+Enter prev · Esc close") {
		t.Fatalf("Ctrl+F search bar missing:\n%s", h.screen())
	}
	h.runes("error_")
	screen := h.screen()
	if !strings.Contains(screen, "Find: error_▏  1/2") || !strings.Contains(screen, "↑ Scrolled") {
		t.Fatalf("search did not jump to first match:\n%s", screen)
	}
	if !strings.Contains(screen, "ERROR_ALPHA") || strings.Contains(screen, "ERROR_BETA") {
		t.Fatalf("first match not in viewport:\n%s", screen)
	}

	h.key("enter")
	screen = h.screen()
	if !strings.Contains(screen, "Find: error_▏  2/2") || !strings.Contains(screen, "ERROR_BETA") {
		t.Fatalf("Enter did not jump to second match:\n%s", screen)
	}
	if strings.Contains(screen, "ERROR_ALPHA") {
		t.Fatalf("first match still visible on second match:\n%s", screen)
	}

	h.key("enter")
	if !strings.Contains(h.screen(), "Find: error_▏  1/2") {
		t.Fatalf("Enter did not wrap to first match:\n%s", h.screen())
	}
	shiftEnter := tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift}
	h.m.RunCmd(h.m.ApplyKey(shiftEnter))
	if !strings.Contains(h.screen(), "Find: error_▏  2/2") {
		t.Fatalf("Shift+Enter did not step back:\n%s", h.screen())
	}

	h.key("esc")
	screen = h.screen()
	if strings.Contains(screen, "Find:") {
		t.Fatalf("Esc did not close search cleanly:\n%s", screen)
	}
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("Esc left session view: %v", h.m.State().View)
	}
}

func TestAppCopyCommandCopiesLastAssistantReply(t *testing.T) {
	var copied []string
	copyFn := func(s string) error {
		copied = append(copied, s)
		return nil
	}
	h := newHarnessWithConfig(t, nil, func(cfg *app.Config) { cfg.CopyFunc = copyFn })
	h.ready()
	seedSession(h, "s1", "copy-session", "/tmp", "idle")
	notifyText(h, "s1", "first reply\n", 1)
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "tool_call", "toolCallId": "tc1", "title": "check",
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})
	want := "final answer\nwith 中文 & symbols\n"
	notifyText(h, "s1", want, 3)
	h.m.SelectSession("s1")

	h.runes("/copy")
	h.key("enter")
	if len(copied) != 1 || copied[0] != want {
		t.Fatalf("copied text = %q, want %q", copied, want)
	}
	wantNotice := fmt.Sprintf("Copied %d chars to clipboard", len([]rune(want)))
	if !strings.Contains(h.screen(), wantNotice) {
		t.Fatalf("copy notice %q missing:\n%s", wantNotice, h.screen())
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("/copy leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}

	// Alias /cp works too.
	h.runes("/cp")
	h.key("enter")
	if len(copied) != 2 || copied[1] != want {
		t.Fatalf("/cp alias did not copy last reply: %q", copied)
	}

	// No assistant reply -> friendly notice, no clipboard call, no prompt.
	seedSession(h, "s2", "empty-copy-session", "/tmp", "idle")
	h.m.SelectSession("s2")
	h.runes("/copy")
	h.key("enter")
	if len(copied) != 2 || !strings.Contains(h.screen(), "No assistant reply to copy") {
		t.Fatalf("empty copy did not show notice:\n%s", h.screen())
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("/copy on empty session leaked to session/prompt")
	}
}
