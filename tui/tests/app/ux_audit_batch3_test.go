package app_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestDashboardEscAndCtrlBackslashDoNotQuitWithoutConfirmation(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "dash-quit-guard", "/tmp", "idle")

	// Ctrl+\ on Dashboard must never quit.
	cmd := h.m.ApplyKey(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
	if cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Fatal("Ctrl+\\ on Dashboard quit TUI immediately")
		}
	}

	// Two Esc presses on Dashboard must not immediately exit either.
	for i := 0; i < 2; i++ {
		c := h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEscape})
		if c != nil {
			if _, ok := c().(tea.QuitMsg); ok {
				t.Fatalf("Esc #%d on Dashboard quit TUI without confirmation", i+1)
			}
		}
	}
}

func TestDeleteArmExpiresAndBackspaceNeverArmsDelete(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "del-arm-expire", "/tmp", "idle")

	// Backspace alone must not arm delete.
	h.key("backspace")
	if strings.Contains(h.screen(), "Press Ctrl+X again") {
		t.Fatalf("Backspace armed session archive:\n%s", h.screen())
	}

	h.key("down") // select a session row so Ctrl+X has a target
	h.key("ctrl+x")
	if !strings.Contains(h.screen(), "Press Ctrl+X again") {
		t.Fatalf("Ctrl+X did not arm archive confirmation banner:\n%s", h.screen())
	}
	// Advance clock beyond the 2s window and drive one real tickMsg from the
	// scheduled tick command in Init's BatchMsg.
	h.clock = h.clock.Add(3 * time.Second)
	b, ok := h.m.Init()().(tea.BatchMsg)
	if !ok || len(b) < 3 {
		t.Fatalf("expected tick in Init batch: %T", b)
	}
	tickMsg := b[len(b)-1]()
	h.m.Update(tickMsg)
	if strings.Contains(h.screen(), "Press Ctrl+X again") {
		t.Fatalf("archive confirmation banner lingered past its window:\n%s", h.screen())
	}
}

func TestDashboardClickGroupHeaderAndMoreExpands(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	now := h.clock.UnixMilli()
	seedSession(h, "s-cold", "cold-inactive-task", "/tmp", "inactive")

	// Inactive group is collapsed by default -> row hidden behind ▸ Inactive header.
	if strings.Contains(h.screen(), "cold-inactive-task") {
		t.Fatalf("inactive row should start collapsed:\n%s", h.screen())
	}
	lines := strings.Split(h.screen(), "\n")
	headerY := -1
	for i, l := range lines {
		if strings.Contains(l, "Inactive (") {
			headerY = i
			break
		}
	}
	if headerY < 0 {
		t.Fatalf("Inactive section header missing:\n%s", h.screen())
	}
	h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 8, Y: headerY})
	if !strings.Contains(h.screen(), "cold-inactive-task") {
		t.Fatalf("clicking Inactive header did not expand group:\n%s", h.screen())
	}

	// Aged idle sessions beyond the default visible window produce a "N more" row.
	rows := make([]any, 0, 14)
	for i := 0; i < 14; i++ {
		rows = append(rows, map[string]any{
			"sessionId": "aged-" + strings.Repeat("x", i+1), "title": "aged-task-" + strings.Repeat("0", i),
			"cwd": "/tmp", "activity": "idle", "lastChangeUnixMs": now - 4*3600_000 - int64(i)*60_000,
		})
	}
	rows[13] = map[string]any{
		"sessionId": "oldest-hidden", "title": "OLDEST_HIDDEN_TASK",
		"cwd": "/tmp", "activity": "idle", "lastChangeUnixMs": now - 10*3600_000,
	}
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": rows})

	moreY := -1
	for i, l := range strings.Split(h.screen(), "\n") {
		trim := strings.TrimSpace(l)
		if strings.HasSuffix(trim, " more") {
			moreY = i
			break
		}
	}
	if moreY < 0 {
		t.Fatalf("expected 'N more' row in collapsed idle list:\n%s", h.screen())
	}
	h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 10, Y: moreY})
	afterMore := h.screen()
	if strings.Contains(afterMore, "more") && strings.Contains(afterMore, "6 more") {
		t.Fatalf("clicking 'N more' row did not expand idle group:\n%s", afterMore)
	}
	if !strings.Contains(afterMore, "aged-task-") {
		t.Fatalf("aged idle tasks not visible after expansion:\n%s", afterMore)
	}
}
