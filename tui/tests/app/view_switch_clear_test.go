package app_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/theme"
)

// containsClearScreen reports whether cmd (including nested batches) emits the
// Bubble Tea clearScreenMsg. It stops at the first match so follow-up commands
// with side effects are not executed unnecessarily.
func containsClearScreen(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if containsClearScreen(c) {
				return true
			}
		}
		return false
	}
	return msg == tea.ClearScreen()
}

// TestAppViewSwitchRequestsClearScreen verifies issue 0856 §3.5: Dashboard↔Session
// transitions emit tea.ClearScreen so Bubble Tea's differential renderer cannot
// leave roster rows behind on a real PTY.
func TestAppViewSwitchRequestsClearScreen(t *testing.T) {
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	h := newHarnessWithConfig(t, func(r *fakeRPC) {
		r.setHandler("session/new", func(map[string]any) any {
			return map[string]any{"sessionId": "s-new"}
		})
	}, func(cfg *app.Config) { cfg.StartNew = true })
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("initial view = %v, want dashboard", h.m.State().View)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.m.Transport().WaitReady(ctx); err != nil {
		t.Fatalf("transport handshake: %v", err)
	}
	cmd := h.m.ApplyStatus(client.StatusEvent{State: client.ConnReady, Generation: 1})
	if cmd == nil {
		t.Fatal("ConnReady did not return a sync command")
	}
	// syncDoneMsg triggers the --new launch intent, which calls session/new.
	_, cmd = h.m.Update(cmd())
	if cmd == nil {
		t.Fatal("first sync did not return the launch intent command")
	}
	// sessionCreatedMsg switches Dashboard→Session; Update must request a clear.
	_, cmd = h.m.Update(cmd())
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("view = %v, want session", h.m.State().View)
	}
	if !containsClearScreen(cmd) {
		t.Fatal("Dashboard→Session transition did not emit tea.ClearScreen")
	}
	if h.m.PendingClearScreen() {
		t.Fatal("pending clear was not consumed by Update")
	}
	// Ordinary frames must not spam screen clears.
	_, cmd = h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	if containsClearScreen(cmd) {
		t.Fatal("steady-state Update emitted tea.ClearScreen")
	}
	// Ctrl+\ returns Session→Dashboard and must also clear.
	_, cmd = h.m.Update(ctrlRune('\\'))
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("view = %v, want dashboard", h.m.State().View)
	}
	if !containsClearScreen(cmd) {
		t.Fatal("Session→Dashboard transition did not emit tea.ClearScreen")
	}
}

// TestAppSessionEmptyLinesUseThemeBackground verifies that every empty row of
// a --new session view is padded with opaque theme-background cells. Plain
// trailing spaces are skipped by Bubble Tea's differential redraw, which left
// dashboard roster rows visible after switching views (issue 0856).
func TestAppSessionEmptyLinesUseThemeBackground(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_THEME", "wonderful-night")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))
	const width, height = 120, 36
	h := newHarnessWithConfig(t, func(r *fakeRPC) {
		r.setHandler("session/new", func(map[string]any) any {
			return map[string]any{"sessionId": "s-new"}
		})
	}, func(cfg *app.Config) { cfg.StartNew = true })
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("StartNew did not enter session view: %v", h.m.State().View)
	}

	bg := backgroundRGB(theme.Dark().Bg)
	lines := assertFullWidthClearedRows(t, rawScreen(h), width)
	empty := 0
	for i, l := range lines {
		if strings.TrimSpace(ansi.Strip(l)) != "" {
			continue
		}
		empty++
		if !strings.Contains(l, bg) {
			t.Fatalf("empty transcript row %d lacks theme background SGR:\n%s", i, l)
		}
	}
	if empty < 10 {
		t.Fatalf("expected at least 10 empty transcript rows in %dx%d session, got %d", width, height, empty)
	}
}
