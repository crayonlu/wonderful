package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func installResumeHandler(h *harness) {
	h.rpc.setHandler("session/list", func(map[string]any) any {
		return map[string]any{"sessions": []map[string]any{
			{"sessionId": "sess-alpha-0001", "title": "Alpha session", "cwd": "/tmp"},
			{"sessionId": "sess-beta-0002", "title": "Beta session", "cwd": "/tmp"},
			{"sessionId": "child-subagent-01", "title": "Subagent child",
				"isSubagent": true, "parentSessionId": "sess-alpha-0001"},
			{"sessionId": "sess-gamma-0003", "cwd": "/tmp"},
		}}
	})
}

func TestAppCtrlPOpensCommandPalette(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "palette-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.m.RunCmd(h.m.ApplyKey(ctrlRune('p')))
	screen := h.screen()
	for _, want := range []string{"/ commands", "/resume", "/quit"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("Ctrl+P palette missing %q:\n%s", want, screen)
		}
	}

	// ? still opens the help overlay, not the command palette.
	h.key("esc")
	h.key("backspace") // remove the "/" inserted by Ctrl+P
	h.key("esc")       // unfocus prompt to scrollback
	h.key("?")
	screen = h.screen()
	if !strings.Contains(screen, "Keybindings") || strings.Contains(screen, "/ commands") {
		t.Fatalf("? did not open help cleanly:\n%s", screen)
	}
	h.key("esc")

	// Ctrl+P also works from the Dashboard view.
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEscape}))
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("expected Dashboard view, got %v", h.m.State().View)
	}
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('p')))
	screen = h.screen()
	if !strings.Contains(screen, "/ commands") || !strings.Contains(screen, "/resume") {
		t.Fatalf("Dashboard Ctrl+P did not open palette:\n%s", screen)
	}
}

func TestAppResumePickerListsAndLoadsSession(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "current-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	installResumeHandler(h)
	base := h.rpc.callCount("session/list")

	// Ctrl+R calls session/list and shows the fuzzy picker.
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('r')))
	if got := h.rpc.callCount("session/list"); got != base+1 {
		t.Fatalf("Ctrl+R issued %d session/list calls, want %d", got, base+1)
	}
	screen := h.screen()
	for _, want := range []string{"Resume session", "Alpha session", "Beta session", "sess-gam"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("resume picker missing %q:\n%s", want, screen)
		}
	}
	for _, unwanted := range []string{"Subagent child", "child-subagent-01"} {
		if strings.Contains(screen, unwanted) {
			t.Fatalf("subagent leaked into resume picker (%q):\n%s", unwanted, screen)
		}
	}

	// Fuzzy filter then Enter calls session/load and enters that session.
	h.runes("beta")
	if strings.Contains(h.screen(), "Alpha session") || !strings.Contains(h.screen(), "Beta session") {
		t.Fatalf("resume filter did not narrow:\n%s", h.screen())
	}
	h.key("enter")
	calls := h.rpc.callsOf("session/load")
	if len(calls) != 1 {
		t.Fatalf("Enter did not call session/load: %+v", calls)
	}
	args, _ := json.Marshal(calls[0].Params)
	if !strings.Contains(string(args), `"sessionId":"sess-beta-0002"`) {
		t.Fatalf("session/load params = %s", args)
	}
	if got := h.m.State().ActiveSessionID; got != "sess-beta-0002" {
		t.Fatalf("ActiveSessionID = %q, want sess-beta-0002", got)
	}
	if h.m.State().View != reducer.ViewSession || strings.Contains(h.screen(), "Resume session") {
		t.Fatalf("did not enter loaded session:\n%s", h.screen())
	}

	// /resume opens the same picker (and Enter selects the first row).
	h.runes("/resume")
	h.key("enter")
	if got := h.rpc.callCount("session/list"); got != base+2 {
		t.Fatalf("/resume did not call session/list: %d", got)
	}
	if !strings.Contains(h.screen(), "Alpha session") {
		t.Fatalf("/resume picker missing title:\n%s", h.screen())
	}
	h.key("enter")
	if got := h.m.State().ActiveSessionID; got != "sess-alpha-0001" {
		t.Fatalf("/resume Enter selected %q, want sess-alpha-0001", got)
	}

	// /resume <id> loads directly without opening the picker.
	h.runes("/resume sess-gamma-0003")
	h.key("enter")
	if got := h.m.State().ActiveSessionID; got != "sess-gamma-0003" {
		t.Fatalf("/resume <id> selected %q, want sess-gamma-0003", got)
	}
	if strings.Contains(h.screen(), "Resume session") {
		t.Fatalf("/resume <id> opened the picker:\n%s", h.screen())
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("resume commands leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
}

func TestAppSlashEscClearsTriggerDraft(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "esc-draft-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/")
	if !strings.Contains(h.screen(), "/ commands") {
		t.Fatalf("typing / did not open slash palette:\n%s", h.screen())
	}
	h.key("esc")
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("Esc left slash trigger draft %q, want empty", got)
	}
	if strings.Contains(h.screen(), "↑/↓ select · Tab complete") {
		t.Fatalf("Esc did not close slash palette:\n%s", h.screen())
	}
	// The next text must not inherit the "/" trigger.
	h.runes("hello")
	if got := h.m.State().Sessions["s1"].Draft; got != "hello" {
		t.Fatalf("draft after Esc + typing = %q, want hello", got)
	}

	// Esc on an argument draft ("/model " with whitespace) keeps the draft.
	for i := 0; i < len("hello"); i++ {
		h.key("backspace")
	}
	h.runes("/model ")
	if !strings.Contains(h.screen(), "/ model") {
		t.Fatalf("/model <space> did not open argument combobox:\n%s", h.screen())
	}
	h.key("esc")
	if got := h.m.State().Sessions["s1"].Draft; got != "/model " {
		t.Fatalf("Esc cleared argument draft: got %q, want /model ", got)
	}
}

func TestAppEmptyPromptQuestionOpensHelp(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "help-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	if !h.m.PromptFocused() {
		t.Fatal("expected prompt focus in session view")
	}

	h.key("?")
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("? on empty prompt did not open help:\n%s", h.screen())
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("? inserted into empty draft: %q", got)
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("Esc did not close help:\n%s", h.screen())
	}

	// Non-empty draft: ? stays an ordinary character.
	h.runes("hello?")
	if got := h.m.State().Sessions["s1"].Draft; got != "hello?" {
		t.Fatalf("? in non-empty draft = %q, want hello?", got)
	}
	if strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("? in non-empty draft opened help:\n%s", h.screen())
	}
}

func TestAppQuitSlashExitsWithoutPrompt(t *testing.T) {
	for _, slash := range []string{"/quit", "/exit"} {
		t.Run(slash, func(t *testing.T) {
			h := newHarness(t, nil)
			h.ready()
			seedSession(h, "s1", "quit-session", "/tmp", "idle")
			h.m.SelectSession("s1")

			h.runes(slash)
			cmd := h.m.ApplyKey(keyMsg("enter"))
			if cmd == nil {
				t.Fatalf("%s did not return a quit command", slash)
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatalf("%s did not emit tea.QuitMsg", slash)
			}
			if got := h.rpc.callCount("session/prompt"); got != 0 {
				t.Fatalf("%s sent %d session/prompt calls", slash, got)
			}
		})
	}

	// Real PTY Enter encodings (CR as ctrl+m, bare LF as ctrl+j) must also
	// execute the highlighted /quit palette entry instead of only completing it.
	for _, submit := range []tea.KeyPressMsg{
		{Code: tea.KeyEnter},
		{Code: 'm', Text: "m", Mod: tea.ModCtrl},
		{Code: 'j', Mod: tea.ModCtrl},
	} {
		h := newHarness(t, nil)
		h.ready()
		seedSession(h, "s1", "quit-pty-session", "/tmp", "idle")
		h.m.SelectSession("s1")

		h.runes("/quit")
		cmd := h.m.ApplyKey(submit)
		if cmd == nil {
			t.Fatalf("Enter encoding %+v did not return a quit command (draft %q)",
				submit, h.m.State().Sessions["s1"].Draft)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatalf("Enter encoding %+v did not emit tea.QuitMsg", submit)
		}
		if got := h.rpc.callCount("session/prompt"); got != 0 {
			t.Fatalf("Enter encoding %+v sent %d session/prompt calls", submit, got)
		}
	}
}

func TestAppCtrlMModelPickerOnScrollback(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "model-chord", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEscape})) // unfocus prompt

	h.m.RunCmd(h.m.ApplyKey(ctrlRune('m')))
	screen := h.screen()
	if !strings.Contains(screen, "Choose model") {
		t.Fatalf("Ctrl+M on scrollback did not open model picker:\n%s", screen)
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Choose model") {
		t.Fatal("Esc did not close model picker")
	}
}
