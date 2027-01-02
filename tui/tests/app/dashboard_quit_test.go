package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestAppDashboardSlashQuitExits keeps /quit and /exit local on the Dashboard
// (0859): Grok's Dashboard "/" types into the dispatch prompt with slash completion.
func TestAppDashboardSlashQuitExits(t *testing.T) {
	submits := []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}},
		{"cr", tea.KeyPressMsg{Code: 'm', Text: "m", Mod: tea.ModCtrl}},
		{"lf", tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}},
	}
	for _, slash := range []string{"/quit", "/exit"} {
		for _, submit := range submits {
			t.Run(slash+"-"+submit.name, func(t *testing.T) {
				h := newHarness(t, nil)
				h.ready()
				seedThreeSessions(h)
				h.runes(slash)
				// Slash completion menu is open with "/quit" highlighted, draft shows literal "/...".
				if !strings.Contains(h.screen(), slash) {
					t.Fatalf("%s draft not shown on Dashboard composer:\\n%s", slash, h.screen())
				}
				cmd := h.m.ApplyKey(submit.key)
				if !isQuitCmd(cmd) {
					t.Fatalf("%s + %s did not emit tea.QuitMsg", slash, submit.name)
				}
				h.m.RunCmd(cmd)
				if h.rpc.callCount("session/prompt") != 0 {
					t.Fatalf("%s sent %d session/prompt calls", slash, h.rpc.callCount("session/prompt"))
				}
			})
		}
	}

	// Unknown slash text in dispatch input stays local and never quits or prompts.
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)
	h.runes("/hello")
	cmd := h.m.ApplyKey(keyMsg("enter"))
	if isQuitCmd(cmd) {
		t.Fatal("/hello unexpectedly quit TUI")
	}
	h.m.RunCmd(cmd)
	if h.rpc.callCount("session/prompt") != 0 || h.rpc.callCount("session/new") != 0 {
		t.Fatalf("/hello spawned session or prompt: prompt=%d new=%d",
			h.rpc.callCount("session/prompt"), h.rpc.callCount("session/new"))
	}

	// Dashboard Ctrl+P palette selecting /quit still quits.
	for _, filter := range []string{"arrows", "type"} {
		t.Run("palette-"+filter, func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			seedThreeSessions(h)
			h.m.RunCmd(h.m.ApplyKey(ctrlRune('p')))
			if !strings.Contains(h.screen(), "/quit") {
				t.Fatalf("palette did not list /quit:\\n%s", h.screen())
			}
			if filter == "type" {
				h.runes("quit")
			} else {
				// Move down until /quit is highlighted (palette order is stable).
				for i := 0; i < 25 && !strings.Contains(h.screen(), "❯ /quit"); i++ {
					h.key("down")
				}
			}
			h.key("enter")
			if h.rpc.callCount("session/prompt") != 0 {
				t.Fatal("palette /quit leaked to session/prompt")
			}
		})
	}
}
