package app_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func TestAppSubmitRestoresStashedDraft(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/prompt", func(map[string]any) any {
			return map[string]any{"stopReason": "end_turn"}
		})
	})
	h.ready()
	seedSession(h, "s1", "stash-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("keep this draft")
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('s')))
	if strings.Contains(h.screen(), "keep this draft") {
		t.Fatalf("stashed draft still visible:\n%s", h.screen())
	}
	if !strings.Contains(h.screen(), "Stashed") {
		t.Fatalf("composer missing Stashed caption:\n%s", h.screen())
	}
	h.runes("send this")
	h.key("enter")
	if !strings.Contains(h.screen(), "keep this draft") {
		t.Fatalf("stash not restored after submit:\n%s", h.screen())
	}
}

func TestAppStashRestoreKeepsComposerIntact(t *testing.T) {
	for _, sz := range []struct{ w, h int }{{215, 59}, {40, 20}} {
		h := newHarness(t, nil)
		h.ready()
		h.m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		seedSession(h, "s1", "stash-session", "/tmp", "idle")
		h.m.SelectSession("s1")
		h.runes("STASH_DRAFT_OK")
		h.m.RunCmd(h.m.ApplyKey(ctrlRune('s')))
		h.m.RunCmd(h.m.ApplyKey(ctrlRune('s')))
		screen := h.screen()
		if !strings.Contains(screen, "› STASH_DRAFT_OK") && !strings.Contains(screen, "STASH_DRAFT_OK") {
			t.Fatalf("%dx%d restore missing draft:\n%s", sz.w, sz.h, screen)
		}
		if strings.Contains(screen, "Stashed") {
			t.Fatalf("%dx%d Stashed caption remained after restore:\n%s", sz.w, sz.h, screen)
		}
		if !strings.Contains(screen, "╯") {
			t.Fatalf("%dx%d composer bottom broken after restore:\n%s", sz.w, sz.h, screen)
		}
	}
}

func TestHelpFilterShowsMatchingRows(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "help-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.key("?")
	h.runes("resume")
	screen := h.screen()
	if !strings.Contains(screen, "resume") {
		t.Fatalf("filtered help missing resume:\n%s", screen)
	}
	if strings.Contains(screen, "Simple vs Vim") {
		t.Fatalf("filtered help still shows unrelated section:\n%s", screen)
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("Esc did not close filtered help:\n%s", h.screen())
	}
}

func TestCtrlETogglesThinkingWithoutTools(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "think-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc1",
			"title":         "edit main.go",
			"status":        "completed",
			"content": []any{
				map[string]any{"type": "diff", "path": "main.go", "oldText": "old\n", "newText": "new\n"},
			},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]any{"type": "text", "text": "THINK_HEAD " + strings.Repeat("x", 80) + " THINK_TAIL_OK"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})
	h.key("tab") // focus scrollback so Ctrl+E is the thinking chord, not EOL
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('e')))
	var toolExp, thinkExp bool
	for _, e := range h.m.State().Sessions["s1"].Entries {
		switch e.Kind {
		case reducer.EntryToolCall:
			toolExp = e.Expanded
		case reducer.EntryThinking:
			thinkExp = e.Expanded
		}
	}
	if !thinkExp {
		t.Fatal("Ctrl+E did not expand thinking")
	}
	if toolExp {
		t.Fatal("Ctrl+E expanded a tool card")
	}
	if h.m.FollowTail() {
		t.Fatal("expanding thinking left followTail on")
	}
	if !strings.Contains(h.screen(), "TAIL_OK") {
		t.Fatalf("expanded thinking missing tail:\n%s", h.screen())
	}
}
