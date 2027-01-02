package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func pressKey(h *harness, k tea.KeyPressMsg) {
	h.m.RunCmd(h.m.ApplyKey(k))
}

func cmdProducesQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); ok {
		return true
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if c == nil {
				continue
			}
			if _, ok := c().(tea.QuitMsg); ok {
				return true
			}
		}
	}
	return false
}

func TestGrokConfigMultilineAndFollowUpBehavior(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "cfg-sess", "/tmp", "working")
	h.writeConfig("[ui]\nmultiline_default = true\nfollow_up_behavior = \"queue\"\n")
	h.rebuild()
	h.ready()
	h.m.SelectSession("s1")
	pressKey(h, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := h.m.State().Sessions["s1"].Draft; got != "\n" {
		t.Fatalf("multiline Enter draft = %q, want newline", got)
	}
	h.runes("queued body")
	pressKey(h, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
	if got := h.m.State().Sessions["s1"].Draft; strings.TrimSpace(got) != "" {
		t.Fatalf("Alt+Enter in multiline did not submit: %q", got)
	}
	time.Sleep(150 * time.Millisecond)
	if h.rpc.callCount("_com.wonderful/session/follow_up") != 1 {
		t.Fatalf("follow_up RPC calls = %d, want 1", h.rpc.callCount("_com.wonderful/session/follow_up"))
	}
	if h.rpc.callCount("_com.wonderful/session/steer") != 0 {
		t.Fatal("steer RPC called despite follow_up_behavior=queue")
	}
	if !strings.Contains(h.screen(), "queue") {
		t.Fatalf("footer did not show Enter queue while working:\n%s", h.screen())
	}
}

func TestGrokConfigDoubleEscRewindAndShowThinking(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig("[ui]\nshow_thinking_blocks = false\ndouble_escape = \"rewind\"\n")
	h.rebuild()
	h.ready()
	seedSession(h, "s1", "rewind-sess", "/tmp", "idle")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]any{"type": "text", "text": "SECRET_REASONING_STEP"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": "visible answer"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})
	h.m.SelectSession("s1")
	sc := h.screen()
	if strings.Contains(sc, "SECRET_REASONING_STEP") || !strings.Contains(sc, "◇ thinking") {
		t.Fatalf("thinking entry not collapsed to bare label with show_thinking_blocks=false:\n%s", sc)
	}
	// Positive control: turning show_thinking_blocks back on reveals the preview.
	h.writeConfig("[ui]\ndouble_escape = \"rewind\"\n")
	h.rebuild()
	h.ready()
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]any{"type": "text", "text": "SECRET_REASONING_STEP"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	if !strings.Contains(h.screen(), "SECRET_REASONING_STEP") {
		t.Fatalf("positive control: default config hid thinking preview:\n%s", h.screen())
	}
	// Restore double_escape=rewind for Esc ladder check (draft must be empty).
	h.writeConfig("[ui]\nshow_thinking_blocks = false\ndouble_escape = \"rewind\"\n")
	h.rebuild()
	h.ready()
	h.m.SelectSession("s1")
	h.key("esc")
	h.key("esc")
	if !strings.Contains(h.screen(), "rewind") {
		t.Fatalf("double Esc did not open rewind modal:\n%s", h.screen())
	}
}

func TestGrokConfigToolDensityAndMinimalHints(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig("[ui]\ntool_call_density = \"detailed\"\nshortcut_hints = \"minimal\"\n")
	h.rebuild()
	h.ready()
	seedSession(h, "s1", "density-sess", "/tmp", "idle")
	out := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nl11\nl12"
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "tool_call", "toolCallId": "tc-d", "title": "run_shell", "kind": "execute",
			"status":  "completed",
			"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": out}}},
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})
	h.m.SelectSession("s1")
	detailedScreen := h.screen()
	if !strings.Contains(detailedScreen, "l10") {
		t.Fatalf("detailed density did not expand tool output:\n%s", detailedScreen)
	}
	if strings.Contains(detailedScreen, "/ cmds") {
		t.Fatalf("minimal shortcut_hints still showed / cmds:\n%s", detailedScreen)
	}
	h.runes("x")
	if !strings.Contains(h.screen(), "cmds") {
		t.Fatalf("typing draft did not restore contextual hints:\n%s", h.screen())
	}
	pressKey(h, tea.KeyPressMsg{Code: 'u', Text: "u", Mod: tea.ModCtrl}) // clear draft "x"
	h.runes("/compact-mode")
	h.key("enter")
	if !strings.Contains(h.screen(), "Compact mode: on") {
		t.Fatalf("/compact-mode did not enable compact mode:\n%s", h.screen())
	}
}

func TestGrokConfigKeybindingsReplaceDefaultsAndVimAll(t *testing.T) {
	kbPath := filepath.Join(t.TempDir(), "keybindings.toml")
	if err := os.WriteFile(kbPath, []byte("[agent_screen]\nmodel_picker = \"F6\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_KEYBINDINGS_FILE", kbPath)
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "kb-sess", "/tmp", "idle")
	h.writeConfig("[features]\nkeybindings = true\n[keys]\nvim = \"all\"\n")
	h.rebuild()
	h.ready()
	h.m.SelectSession("s1")

	pressKey(h, tea.KeyPressMsg{Code: tea.KeyF6})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(h.screen(), "Choose model") {
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(h.screen(), "Choose model") {
		t.Fatalf("F6 did not open model picker:\n%s", h.screen())
	}
	h.key("esc")
	pressKey(h, tea.KeyPressMsg{Code: 'm', Text: "m", Mod: tea.ModCtrl})
	time.Sleep(50 * time.Millisecond)
	if strings.Contains(h.screen(), "Choose model") {
		t.Fatalf("Ctrl+M still opened model picker after rebind:\n%s", h.screen())
	}

	h.runes("draft abc")
	h.key("esc") // Insert -> Normal
	if !strings.Contains(h.screen(), "[NORMAL]") {
		t.Fatalf("prompt vim Normal indicator missing:\n%s", h.screen())
	}
	before := h.m.State().Sessions["s1"].Draft
	h.key("x")
	after := h.m.State().Sessions["s1"].Draft
	if after == before {
		t.Fatalf("Normal mode x did not delete character: before=%q after=%q", before, after)
	}
	h.key("i")
	h.runes("Z")
	if !strings.Contains(h.m.State().Sessions["s1"].Draft, "Z") {
		t.Fatalf("Insert mode i did not resume insertion: %q", h.m.State().Sessions["s1"].Draft)
	}
}

func TestGrokConfigPageFlipOnSendAndWheelSettings(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig("[ui]\npage_flip_on_send = true\nscroll_lines = 1\ninvert_scroll = true\n")
	h.rebuild()
	h.ready()
	seedSession(h, "s1", "scroll-cfg", "/tmp", "idle")
	seedTranscript(h, "s1", 60)
	h.m.SelectSession("s1")
	// Start following tail.
	_, _ = h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	// Follow tail explicitly via End in scrollback.
	h.key("esc")
	pressKey(h, tea.KeyPressMsg{Code: tea.KeyEnd})
	if !h.m.FollowTail() {
		t.Fatalf("End did not follow tail: scrollTop=%d", h.m.ScrollTop())
	}
	// Invert scroll + scroll_lines=1: wheel DOWN moves viewport UP by exactly 1 line.
	_, _ = h.m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if h.m.FollowTail() {
		t.Fatal("inverted wheelDown from bottom should leave followTail")
	}
	topUp := h.m.ScrollTop()
	// Inverted wheel UP moves viewport DOWN by exactly 1 line.
	_, _ = h.m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if h.m.ScrollTop() != topUp+1 {
		t.Fatalf("scroll_lines=1 inverted wheelUp moved from %d to %d, want %d", topUp, h.m.ScrollTop(), topUp+1)
	}

	// Focus prompt, send a prompt: page_flip_on_send pins prompt and unfollows tail.
	h.key("tab")
	h.runes("PINNED_TOP_PROMPT")
	pressKey(h, tea.KeyPressMsg{Code: tea.KeyEnter})
	if h.m.FollowTail() {
		t.Fatalf("page_flip_on_send=true kept followTail on long transcript (top=%d)", h.m.ScrollTop())
	}
	if !strings.Contains(h.screen(), "PINNED_TOP_PROMPT") {
		t.Fatalf("pinned prompt not visible on screen:\n%s", h.screen())
	}
}

func TestGrokConfigDefaultSelectedPermissionAndSingleCtrlC(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "perm-default", "/tmp", "idle")
	h.writeConfig("[ui]\ndefault_selected_permission = \"reject\"\nsingle_ctrl_c_quit = true\n")
	h.rebuild()
	h.ready()
	h.m.SelectSession("s1")
	h.request("session/request_permission", `"req-grok"`, permissionRequest("int-grok", "echo hi"))
	time.Sleep(100 * time.Millisecond)
	rejectHighlighted := false
	for _, line := range strings.Split(h.screen(), "\n") {
		if strings.Contains(line, "▌") && strings.Contains(line, "Reject") {
			rejectHighlighted = true
		}
	}
	if !rejectHighlighted {
		t.Fatalf("Reject option not preselected:\n%s", h.screen())
	}
	h.key("esc") // dismiss permission modal
	if !cmdProducesQuit(h.m.ApplyKey(tea.KeyPressMsg{Code: 'c', Text: "c", Mod: tea.ModCtrl})) {
		t.Fatal("single_ctrl_c_quit=true did not return tea.Quit on idle empty prompt")
	}

	// Default (false) still asks for a second Ctrl+C.
	h2 := newHarness(t, nil)
	h2.ready()
	seedSession(h2, "s2", "default-ctrlc", "/tmp", "idle")
	h2.m.SelectSession("s2")
	if cmdProducesQuit(h2.m.ApplyKey(tea.KeyPressMsg{Code: 'c', Text: "c", Mod: tea.ModCtrl})) {
		t.Fatal("default Ctrl+C quit without second press")
	}
}
