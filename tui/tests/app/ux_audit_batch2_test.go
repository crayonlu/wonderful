package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestCtrlCClosesPaneWithoutClearingDraftOrQuitting(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "cc-pane", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("draft to keep")

	// Open Todos pane with Ctrl+T, then press Ctrl+C twice.
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('t')))
	if !strings.Contains(h.screen(), "Todos") {
		t.Fatalf("Ctrl+T did not open Todos pane:\n%s", h.screen())
	}
	cmd := h.m.ApplyKey(ctrlRune('c'))
	if cmd != nil {
		if _, isQuit := cmd().(tea.QuitMsg); isQuit {
			t.Fatal("Ctrl+C on Todos pane quit TUI")
		}
	}

	if got := h.m.State().Sessions["s1"].Draft; got != "draft to keep" {
		t.Fatalf("Ctrl+C on Todos pane cleared draft: %q", got)
	}
}

func TestCtrlPDraftRestoredAndRequiredSlashArgStaged(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "pal-draft", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("precious draft")

	h.m.RunCmd(h.m.ApplyKey(ctrlRune('p')))
	h.key("esc")
	if got := h.m.State().Sessions["s1"].Draft; got != "precious draft" {
		t.Fatalf("Ctrl+P + Esc destroyed draft: %q", got)
	}

	// /plan has required <goal>: Enter stages "/plan " into composer rather
	// than entering plan mode with an empty goal.
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('u'))) // clear draft
	h.runes("/plan")
	h.key("enter")
	if got := h.m.State().Sessions["s1"].Draft; got != "/plan " {
		t.Fatalf("Enter on /plan draft = %q, want staged '/plan '", got)
	}
	if calls := h.rpc.opCalls("plan.enter"); len(calls) != 0 {
		t.Fatalf("/plan Enter executed plan.enter with empty goal (%d calls)", len(calls))
	}
}

func TestSearchHighlightKeepsCodeGutterAndEscRestoresFocus(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "srch-gutter", "/tmp", "idle")
	h.m.SelectSession("s1")
	md := "```go\nfunc alpha() int { return 1 }\nfunc beta() int { return 2 }\n```\n"
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": md},
		},
	})

	keyPress(h, ctrlRune('f'))
	h.runes("func")
	raw := h.m.View().Content
	if !strings.Contains(h.screen(), "│") {
		t.Fatalf("search highlight stripped code gutter:\n%s", h.screen())
	}
	if !strings.Contains(raw, "\x1b[7m") {
		t.Fatalf("active search match not highlighted with reverse video")
	}
	h.key("esc")
	if h.m.PromptFocused() != true {
		t.Fatal("Esc from search did not restore previous prompt focus")
	}
	if strings.Contains(h.screen(), "Find:") {
		t.Fatal("search bar still visible after Esc")
	}
}

func TestPermissionPgDnScrollsDetailsAndShortHelpShowsShortcuts(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "perm-pg", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 15})

	h.request("session/request_permission", `"perm-long"`, map[string]any{
		"sessionId": "s1",
		"toolCall": map[string]any{
			"toolCallId": "tc1", "title": "run shell", "kind": "execute",
			"rawInput": map[string]any{"command": strings.Repeat("echo abcdefghijklmnopqrstuvwxyz0123456789 && ", 12)},
		},
		"options": []map[string]any{
			{"optionId": "a1", "name": "Allow once", "kind": "allow_once"},
			{"optionId": "r1", "name": "Reject", "kind": "reject_once"},
		},
	})
	if !strings.Contains(h.screen(), "Permission required") {
		t.Fatalf("permission modal not open:\n%s", h.screen())
	}
	before := h.screen()
	h.key("pgdown")
	after := h.screen()
	if before == after {
		t.Fatalf("PgDown did not scroll permission details:\n%s", after)
	}

	// Short help at 80x12 shows at least one concrete shortcut row.
	h2 := newHarness(t, nil)
	h2.ready()
	seedSession(h2, "s1", "short-help", "/tmp", "idle")
	h2.m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	h2.m.SelectSession("s1")
	h2.key("?")
	scr := h2.screen()
	if !strings.Contains(scr, "Keybindings") || (!strings.Contains(scr, "select") && !strings.Contains(scr, "open")) {
		t.Fatalf("short help shows no shortcut rows at 80x12:\n%s", scr)
	}
}
