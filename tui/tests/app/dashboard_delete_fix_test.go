package app_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func TestDashboardCtrlXArchiveWorksFromAnyEntryAndWithComposerDraft(t *testing.T) {
	for _, mode := range []string{"plain_entry", "with_draft"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			seedSession(h, "s-del", "zombie-idle-task", "/tmp", "idle")
			seedSession(h, "s-keep", "keep-me-task", "/tmp", "idle")
			h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
			h.m.SelectSession("s-del")
			h.m.ApplyKey(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
			_ = h.m.View()

			if mode == "with_draft" {
				// Type a draft into the bottom composer so composer has focus & text.
				clickAt(h, 10, findRow(h.screen(), "Start a task…"))
				h.runes("keep this draft")
				_ = h.m.View()
			}

			h.key("ctrl+x")
			if !strings.Contains(h.screen(), "Press Ctrl+X again to archive") {
				t.Fatalf("first Ctrl+X (%s) did not arm archive banner:\n%s", mode, h.screen())
			}
			h.key("ctrl+x")
			archs := h.rpc.callsOf("_com.wonderful/workspace/archive")
			if len(archs) != 1 || archs[0].Params["sessionId"] != "s-del" {
				t.Fatalf("second Ctrl+X did not archive s-del: %+v", archs)
			}
			if h.rpc.callCount("session/delete") != 0 {
				t.Fatal("Ctrl+X archive must NOT permanently delete session")
			}
			sc := h.screen()
			if strings.Contains(sc, "zombie-idle-task") {
				t.Fatalf("archived row still visible on Dashboard:\n%s", sc)
			}
			if mode == "with_draft" && !strings.Contains(sc, "keep this draft") {
				t.Fatalf("archiving with Ctrl+X clobbered typed dispatch draft:\n%s", sc)
			}
		})
	}
}

func TestDashboardCtrlXOnWorkingCancelsTurnAndNeverArchives(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s-work", "busy-task", "/tmp", "working")
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	_ = h.m.View()

	h.key("ctrl+x")
	h.key("ctrl+x")
	if h.rpc.callCount("session/cancel") == 0 {
		t.Fatal("Ctrl+X on working session did not cancel turn")
	}
	if h.rpc.callCount("_com.wonderful/workspace/archive") != 0 || h.rpc.callCount("session/delete") != 0 {
		t.Fatal("Ctrl+X on working session archived or deleted it")
	}
}

func TestDashboardCtrlXArchiveEscCancelsAndExpires(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "keep-idle", "/tmp", "idle")
	_ = h.m.View()

	h.key("ctrl+x")
	if !strings.Contains(h.screen(), "Press Ctrl+X again") {
		t.Fatalf("expected archive banner:\\n%s", h.screen())
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Press Ctrl+X again") {
		t.Fatalf("Esc did not cancel archive arm:\\n%s", h.screen())
	}

	// Expiry past 2s prevents archiving.
	h.key("ctrl+x")
	h.clock = h.clock.Add(3 * time.Second)
	h.key("ctrl+x")
	if h.rpc.callCount("_com.wonderful/workspace/archive") != 0 {
		t.Fatal("expired Ctrl+X arm still archived session")
	}
}

func TestDashboardSlashDeletePermanentConfirmationSurvivesTyping(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s-slash", "slash-victim-task", "/tmp", "idle")
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	_ = h.m.View()
	clickAt(h, 10, findRow(h.screen(), "Start a task…"))
	_ = h.m.View()

	h.runes("/delete")
	h.key("enter")
	if !strings.Contains(h.screen(), `Type /delete again to delete "slash-victim-task"`) {
		t.Fatalf("first /delete did not render persistent confirmation banner:\n%s", h.screen())
	}

	h.runes("/")
	if !strings.Contains(h.screen(), "Type /delete again to delete") {
		t.Fatalf("typing '/' for second /delete erased confirmation banner:\n%s", h.screen())
	}
	h.runes("delete")
	if !strings.Contains(h.screen(), "Type /delete again to delete") {
		t.Fatalf("typing rest of /delete erased confirmation banner:\n%s", h.screen())
	}
	h.key("enter")
	calls := h.rpc.callsOf("session/delete")
	if len(calls) != 1 || calls[0].Params["sessionId"] != "s-slash" {
		t.Fatalf("second /delete did not call session/delete for s-slash: %+v", calls)
	}
	if strings.Contains(h.screen(), "slash-victim-task") {
		t.Fatalf("deleted session still shown on Dashboard:\n%s", h.screen())
	}
}

func TestResumePickerGrokKeysDThenYDeleteAndSlashSearch(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/list", func(map[string]any) any {
			return map[string]any{"sessions": []map[string]any{
				{"sessionId": "sess-del-1", "title": "old-junk-probe", "cwd": "/tmp"},
				{"sessionId": "sess-keep-2", "title": "real-project-work", "cwd": "/tmp"},
			}}
		})
	})
	h.ready()
	seedSession(h, "s-main", "main-session", "/tmp", "idle")
	h.m.SelectSession("s-main")

	// Ctrl+R in session opens /resume picker (list-focused default).
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('r')))
	if !strings.Contains(h.screen(), "Resume session") || !strings.Contains(h.screen(), "/ to search") {
		t.Fatalf("resume picker not in Grok list-focused layout:\n%s", h.screen())
	}

	// Press 'd' then 'y' on highlighted first row -> permanent delete call, stays in picker.
	h.key("d")
	if !strings.Contains(h.screen(), "Press y to permanently delete") {
		t.Fatalf("d did not arm picker delete:\n%s", h.screen())
	}
	h.key("y")
	calls := h.rpc.callsOf("session/delete")
	if len(calls) != 1 || calls[0].Params["sessionId"] != "sess-del-1" {
		t.Fatalf("d then y did not call session/delete for sess-del-1: %+v", calls)
	}
	if strings.Contains(h.screen(), "old-junk-probe") || h.m.State().View != reducer.ViewDashboard && h.m.State().ActiveSessionID != "s-main" {
		t.Fatalf("deleted row still in resume picker:\n%s", h.screen())
	}

	// Now press "/" -> search mode, type "real", Enter resumes sess-keep-2.
	h.key("/")
	h.runes("real")
	before := len(h.rpc.callsOf("session/load"))
	h.key("enter")
	loads := h.rpc.callsOf("session/load")
	if len(loads) != before+1 || loads[len(loads)-1].Params["sessionId"] != "sess-keep-2" {
		t.Fatalf("search then Enter did not resume sess-keep-2 once: delta=%+v", loads[before:])
	}
}
