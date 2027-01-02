package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestDraftPreservedAcrossHistoryWalkAndMultiLineUp(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "hist-save", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("alpha")
	h.key("enter")
	h.runes("beta")
	h.key("enter")

	h.runes("my half draft")
	h.key("up") // recalls beta via HistoryPrev
	if got := h.m.State().Sessions["s1"].Draft; got != "beta" {
		t.Fatalf("after Up draft = %q, want recalled beta", got)
	}
	h.key("down") // walks past newest -> restores saved in-progress draft
	if got := h.m.State().Sessions["s1"].Draft; got != "my half draft" {
		t.Fatalf("half-written draft lost after Up/Down: got %q", got)
	}

	// Multi-line draft: Up on second line moves cursor to line 1, never recalls.
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}))
	h.runes("line one")
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}))
	h.runes("row2")
	h.key("up")
	if got := h.m.State().Sessions["s1"].Draft; got != "line one\nrow2" {
		t.Fatalf("Up on multi-line draft clobbered draft: %q", got)
	}
	if !strings.Contains(h.screen(), "row2") {
		t.Fatalf("multi-line draft missing after Up:\n%s", h.screen())
	}
}

func TestCtrlMAndCtrlJDoNotAccidentallySubmitInPrompt(t *testing.T) {
	h := newHarness(t, nil)
	seedSession(h, "s1", "chords", "/tmp", "idle")
	h.rpc.mu.Lock()
	h.rpc.sessions = []map[string]any{{"sessionId": "s1"}}
	h.rpc.mu.Unlock()
	h.m.SelectSession("s1")
	h.runes("unsent draft")

	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'm', Mod: tea.ModCtrl}))
	if got := h.rpc.callCount("session/prompt"); got != 0 {
		t.Fatalf("Ctrl+M submitted prompt (%d RPC calls)", got)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "unsent draft" {
		t.Fatalf("Ctrl+M clobbered draft: %q", got)
	}
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'm', Mod: tea.ModCtrl})) // Ctrl+M off multiline again

	// Idle Ctrl+J (and LF encoding with empty Text) must not submit either.
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}))
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}))
	if got := h.rpc.callCount("session/prompt"); got != 0 {
		t.Fatalf("idle Ctrl+J submitted prompt (%d calls)", got)
	}

	// Physical Enter still submits normally.
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if got := h.rpc.callCount("session/prompt"); got != 1 {
		t.Fatalf("physical Enter did not submit: calls=%d screen:\n%s", got, h.screen())
	}
}

func TestAtCompletionUsesCaretAndClosesPopupAfterSpace(t *testing.T) {
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "README.md"), []byte("# demo\n"), 0o600)
	_ = os.WriteFile(filepath.Join(ws, "alpha.go"), []byte("package demo\n"), 0o600)
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "at-caret", ws, "idle")
	h.m.SelectSession("s1")

	h.runes("see @RE end")
	// Move cursor 4 runes left so it sits right after @RE.
	for range 4 {
		h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyLeft}))
	}
	if !strings.Contains(h.screen(), "@ files") {
		t.Fatalf("@ palette did not open at mid-line caret:\n%s", h.screen())
	}
	h.key("tab") // complete README.md
	draft := h.m.State().Sessions["s1"].Draft
	if draft != "see @README.md end" {
		t.Fatalf("mid-line completion draft = %q, want 'see @README.md end'", draft)
	}
	if strings.Contains(h.screen(), "@ files") {
		t.Fatalf("@ popup reopened immediately after file completion:\n%s", h.screen())
	}

	// Typing next word and pressing Enter once must send, not get eaten by popup.
	h.runes("now")
	h.key("enter")
	if got := h.rpc.callCount("session/prompt"); got != 1 {
		t.Fatalf("Enter after @ completion did not submit once (calls=%d):\n%s", got, h.screen())
	}
}

func TestRawMarkdownKeepsFencesAndKeyboardPgUpPagesFromTail(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig("[ui]\nvim_mode = true\n")
	h.rebuild()
	h.ready()
	seedSession(h, "s1", "raw-md", "/tmp", "idle")
	h.m.SelectSession("s1")

	md := "```go\npackage demo\n\nfunc A() {}\n```\n"
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": md},
		},
	})
	h.key("esc") // scrollback focus
	h.key("r")   // raw markdown toggle
	if !strings.Contains(h.screen(), "```go") {
		t.Fatalf("raw markdown mode dropped code fences:\n%s", h.screen())
	}

	// Long transcript: first PgUp from tail scrolls one page, not straight to 0.
	h2 := newHarness(t, nil)
	h2.ready()
	seedSession(h2, "s1", "long-scroll", "/tmp", "idle")
	seedTranscript(h2, "s1", 60)
	h2.m.SelectSession("s1")
	h2.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	h2.key("esc")
	h2.key("pgup")
	if h2.m.FollowTail() || h2.m.ScrollTop() <= 0 {
		t.Fatalf("first PgUp from tail should scroll up one page and detach: follow=%v top=%d",
			h2.m.FollowTail(), h2.m.ScrollTop())
	}
}
