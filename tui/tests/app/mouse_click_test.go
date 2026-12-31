package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func TestMouseClickFocusesSessionComposerAndTranscript(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedSession(h, "s1", "click-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	// Unfocus prompt into scrollback via Esc.
	h.key("esc")
	if strings.Contains(h.screen(), "▏") {
		t.Fatalf("expected unfocused prompt after Esc:\n%s", h.screen())
	}

	// Render so composerTop is recorded, then find the composer body row.
	lines := strings.Split(h.screen(), "\n")
	composerY := -1
	for i, l := range lines {
		if strings.Contains(ansi.Strip(l), "Type to reply") {
			composerY = i
			break
		}
	}
	if composerY < 0 {
		t.Fatalf("composer row not found:\n%s", h.screen())
	}

	// Left-click inside the composer box -> focuses prompt with visible cursor.
	_, cmd := h.m.Update(tea.MouseClickMsg{X: 10, Y: composerY, Button: tea.MouseLeft})
	h.m.RunCmd(cmd)
	if !strings.Contains(h.screen(), "▏") {
		t.Fatalf("clicking composer did not focus prompt:\n%s", h.screen())
	}

	// Typing now inserts into the session draft.
	h.runes("hello")
	if got := h.m.State().Sessions["s1"].Draft; got != "hello" {
		t.Fatalf("draft after click+type = %q, want %q", got, "hello")
	}

	// Clicking the transcript area unfocuses back to scrollback.
	_, cmd = h.m.Update(tea.MouseClickMsg{X: 10, Y: 5, Button: tea.MouseLeft})
	h.m.RunCmd(cmd)
	if strings.Contains(h.screen(), "▏") {
		t.Fatalf("clicking transcript did not unfocus prompt:\n%s", h.screen())
	}
}

func TestMouseClickDashboardComposerAndSessionRows(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedThreeSessions(h)

	lines := strings.Split(h.screen(), "\n")
	composerY := -1
	betaY := -1
	for i, l := range lines {
		plain := ansi.Strip(l)
		if strings.Contains(plain, "Start a task") {
			composerY = i
		}
		if strings.Contains(plain, "beta-session") {
			betaY = i
		}
	}
	if composerY < 0 || betaY < 0 {
		t.Fatalf("missing dashboard composer (%d) or beta row (%d):\n%s", composerY, betaY, h.screen())
	}

	// Clicking the dashboard composer focuses it so even 'n' types into the draft.
	_, cmd := h.m.Update(tea.MouseClickMsg{X: 12, Y: composerY, Button: tea.MouseLeft})
	h.m.RunCmd(cmd)
	if !strings.Contains(h.screen(), "▏") {
		t.Fatalf("clicking dashboard composer did not show cursor:\n%s", h.screen())
	}
	h.runes("new task")
	if !strings.Contains(h.screen(), "new task") {
		t.Fatalf("typing after clicking dashboard composer did not draft text:\n%s", h.screen())
	}
	if h.rpc.callCount("session/new") != 0 {
		t.Fatalf("typing 'n' inside focused dashboard composer should not trigger shortcut session/new")
	}
	h.key("esc") // clears draft
	h.key("esc") // unfocuses composer

	// Clicking a session row selects it; clicking it a second time opens it.
	_, cmd = h.m.Update(tea.MouseClickMsg{X: 12, Y: betaY, Button: tea.MouseLeft})
	h.m.RunCmd(cmd)
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("first click on unselected row should select, not open immediately")
	}
	if !strings.Contains(h.screen(), "▌ beta-session") {
		t.Fatalf("clicking beta-session did not select it:\n%s", h.screen())
	}
	_, cmd = h.m.Update(tea.MouseClickMsg{X: 12, Y: betaY, Button: tea.MouseLeft})
	h.m.RunCmd(cmd)
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("second click on selected row did not open session")
	}
}
