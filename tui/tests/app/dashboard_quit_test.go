package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// TestAppDashboardSlashQuitExits keeps /quit and /exit local on the Dashboard
// (0859): neither may fall into Dashboard search, while /hello still searches.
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
				if got := strings.TrimSpace(strings.TrimPrefix(slash, "/")); !strings.Contains(h.screen(), "╭ Search ") || !strings.Contains(h.screen(), "› "+got) {
					t.Fatalf("%s did not start dashboard search:\n%s", slash, h.screen())
				}
				cmd := h.m.ApplyKey(submit.key)
				if cmd == nil {
					t.Fatalf("%s + %s did not return a quit command", slash, submit.name)
				}
				if _, ok := cmd().(tea.QuitMsg); !ok {
					t.Fatalf("%s + %s did not emit tea.QuitMsg", slash, submit.name)
				}
				if got := h.rpc.callCount("session/prompt"); got != 0 {
					t.Fatalf("%s sent %d session/prompt calls", slash, got)
				}
			})
		}
	}

	// AC-0859-2: other slash queries still search and do not quit.
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)
	h.runes("/hello")
	cmd := h.m.ApplyKey(keyMsg("enter"))
	if cmd != nil {
		if msg := cmd(); msg != nil {
			if _, ok := msg.(tea.QuitMsg); ok {
				t.Fatal("/hello quit the TUI")
			}
		}
	}
	if !strings.Contains(h.screen(), "╭ Search ") || !strings.Contains(h.screen(), "› hello") {
		t.Fatalf("/hello did not stay in dashboard search:\n%s", h.screen())
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("/hello leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}

	// Dashboard Ctrl+P palette selecting /quit must also quit (by arrows or
	// by typing the command name to filter the palette).
	for _, filter := range []string{"arrows", "type"} {
		t.Run("palette-"+filter, func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			seedThreeSessions(h)
			h.m.RunCmd(h.m.ApplyKey(ctrlRune('p')))
			if !strings.Contains(h.screen(), "/quit") {
				t.Fatalf("palette did not list /quit:\n%s", h.screen())
			}
			if filter == "arrows" {
				for i := 0; i < 3; i++ { // compact, status, resume, quit
					h.key("down")
				}
			} else {
				h.runes("quit")
			}
			if !strings.Contains(h.screen(), "❯ /quit") {
				t.Fatalf("palette did not highlight /quit:\n%s", h.screen())
			}
			cmd := h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd == nil {
				t.Fatal("palette /quit did not return a quit command")
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("palette /quit did not emit tea.QuitMsg")
			}
		})
	}

	// Empty dashboard: /quit + Enter also exits instead of dispatching a prompt.
	h = newHarness(t, nil)
	h.ready()
	h.runes("/quit")
	cmd = h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("empty dashboard /quit did not return a quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("empty dashboard /quit did not emit tea.QuitMsg")
	}

	// Session /quit stays unchanged (0853).
	h = newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "quit-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("expected session view, got %v", h.m.State().View)
	}
	h.runes("/quit")
	cmd = h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("session /quit did not return a quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("session /quit did not emit tea.QuitMsg")
	}
}
