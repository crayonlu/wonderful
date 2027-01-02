package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestDashboardForwardDeleteWorksWithoutPriorArrowOrClick(t *testing.T) {
	for _, entry := range []string{"ctrl_bs", "slash_dashboard", "esc_from_session"} {
		t.Run(entry, func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			seedSession(h, "s-del", "zombie-idle-task", "/tmp", "idle")
			seedSession(h, "s-keep", "keep-me-task", "/tmp", "idle")
			h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
			h.m.SelectSession("s-del")

			switch entry {
			case "ctrl_bs":
				h.m.ApplyKey(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
			case "slash_dashboard":
				h.runes("/dashboard")
				h.key("enter")
			case "esc_from_session":
				h.key("esc") // unfocus prompt
				h.key("esc") // Esc home -> Dashboard
			}
			_ = h.m.View()

			h.key("delete")
			if !strings.Contains(h.screen(), "Press Delete again to delete") {
				t.Fatalf("first Delete after %s did not show confirmation banner:\n%s", entry, h.screen())
			}
			h.key("delete")
			if h.rpc.callCount("session/delete") != 1 {
				t.Fatalf("second Delete after %s did not call session/delete (calls=%d):\n%s", entry, h.rpc.callCount("session/delete"), h.screen())
			}
		})
	}
}

func TestDashboardDeleteNotSwallowedByComposerDraft(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "attach-row-task", "/tmp", "idle")
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	clickAt(h, 10, findRow(h.screen(), "Start a task…"))
	h.runes("draft text")
	h.key("down") // move list selection while draft remains non-empty
	_ = h.m.View()

	h.key("delete")
	h.key("delete")
	calls := h.rpc.callsOf("session/delete")
	if len(calls) != 1 || calls[0].Params["sessionId"] != "s1" {
		t.Fatalf("Delete while composer had draft did not delete s1: %+v\n%s", calls, h.screen())
	}
}

func TestDashboardSlashDeleteConfirmationSurvivesTyping(t *testing.T) {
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
		t.Fatalf("first /delete on Dashboard did not render persistent confirmation banner:\n%s", h.screen())
	}

	// Typing the next /delete character by character must not clear the banner.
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
		t.Fatalf("second /delete did not call session/delete for highlighted row s-slash: %+v", calls)
	}
	if strings.Contains(h.screen(), "slash-victim-task") {
		t.Fatalf("deleted session still shown on Dashboard after /delete:\n%s", h.screen())
	}
}

func TestDashboardDeleteEscCancelsAndWorkingRefusesVisibly(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s-work", "busy-task", "/tmp", "working")
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	_ = h.m.View()

	h.key("delete")
	if !strings.Contains(h.screen(), "Cannot delete") {
		t.Fatalf("Delete on working session did not show visible refusal:\n%s", h.screen())
	}
	if h.rpc.callCount("session/delete") != 0 {
		t.Fatal("working session was deleted")
	}

	h.notify("_com.wonderful/roster/changed", map[string]any{
		"upserted": []any{map[string]any{"sessionId": "s-work", "title": "busy-task", "activity": "idle"}},
	})
	h.key("esc")
	_ = h.m.View()

	h.key("delete")
	if !strings.Contains(h.screen(), "Press Delete again") {
		t.Fatalf("expected armed banner: %s", h.screen())
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Press Delete again") {
		t.Fatalf("Esc did not clear armed delete banner:\n%s", h.screen())
	}
	h.key("delete")
	h.key("delete")
	if h.rpc.callCount("session/delete") != 1 {
		t.Fatalf("Delete after Esc cancel should still be able to delete normally, got %d", h.rpc.callCount("session/delete"))
	}
}
