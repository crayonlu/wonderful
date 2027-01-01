package app_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func seedDashboardAlignmentRows(h *harness) {
	now := time.Now()
	rows := []map[string]any{
		{"sessionId": "s1", "title": "Give 2 short Go tips with inline code and a 3-line example", "cwd": "/tmp",
			"activity": "idle", "lastTurnSummary": "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20", "lastChangeUnixMs": now.Add(-2 * time.Minute).UnixMilli()},
		{"sessionId": "s2", "title": "Give 2 short Go tips with inline code and a 2-line example", "cwd": "/tmp",
			"activity": "idle", "lastChangeUnixMs": now.UnixMilli()},
		{"sessionId": "s-1798724176999-1", "title": "s-1798724176999-1", "cwd": "/tmp",
			"activity": "idle", "lastChangeUnixMs": now.Add(-5 * time.Minute).UnixMilli()},
		{"sessionId": "s4", "title": "请从 1 数到 40，每个数字单独一行，不要用工具。", "cwd": "/tmp",
			"activity": "idle", "lastTurnSummary": "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22", "lastChangeUnixMs": now.UnixMilli()},
		{"sessionId": "s5", "title": "请从 1 数到 30，每个数字单独一行，不要用工具。", "cwd": "/tmp",
			"activity": "idle", "lastTurnSummary": "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16", "lastChangeUnixMs": now.UnixMilli()},
	}
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	h.rpc.mu.Lock()
	h.rpc.roster = append(h.rpc.roster, rows...)
	h.rpc.mu.Unlock()
	ups := make([]any, len(rows))
	for i, r := range rows {
		ups[i] = r
	}
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": ups})
}

func assertTimeRightAligned(t *testing.T, screen string, rowCount int) int {
	t.Helper()
	endCol := -1
	for _, l := range strings.Split(screen, "\n") {
		trimmed := strings.TrimRight(l, " ")
		if !strings.HasSuffix(trimmed, "now") && !strings.HasSuffix(trimmed, "2m") && !strings.HasSuffix(trimmed, "5m") {
			continue
		}
		c := textutil.Width(trimmed)
		if endCol < 0 {
			endCol = c
		} else if c != endCol {
			t.Fatalf("timestamp right edge drifted: got %d want %d on row %q", c, endCol, l)
		}
	}
	if endCol < 0 {
		t.Fatalf("expected %d timestamped rows, found none:\n%s", rowCount, screen)
	}
	return endCol
}

// In state-grouped view the section header (Idle (5)) already states the status;
// repeating ○ idle on every row under it is redundant and must be omitted.
func TestDashboardStateGroupOmitsRedundantStatusBadge(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedDashboardAlignmentRows(h)

	screen := h.screen()
	if !strings.Contains(screen, "Idle (5)") {
		t.Fatalf("missing Idle section header:\n%s", screen)
	}
	if strings.Contains(screen, "○ idle") {
		t.Fatalf("per-row idle badge repeated under Idle section header:\n%s", screen)
	}
	assertTimeRightAligned(t, screen, 5)

	// Summary columns remain aligned in the badge-free layout.
	sumCol := -1
	for _, l := range strings.Split(screen, "\n") {
		trimmed := strings.TrimRight(l, " ")
		if !strings.HasSuffix(trimmed, "now") && !strings.HasSuffix(trimmed, "2m") && !strings.HasSuffix(trimmed, "5m") {
			continue
		}
		before, _, ok := strings.Cut(l, "· ")
		if !ok {
			continue
		}
		sc := textutil.Width(before)
		if sumCol < 0 {
			sumCol = sc
		} else if sc != sumCol {
			t.Fatalf("summary column drifted: got %d want %d on row %q", sc, sumCol, l)
		}
	}
	if sumCol < 0 {
		t.Fatalf("expected summary column in state-grouped layout:\n%s", screen)
	}
}

// When a mixed-status section (e.g. Pinned) is present, status badges are
// informative again and must stay aligned across all rows.
func TestDashboardMixedSectionsKeepAlignedStatusBadges(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedDashboardAlignmentRows(h)
	// Pin one idle session via roster upsert so a mixed Pinned section appears.
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{
		map[string]any{"sessionId": "s5", "title": "pinned session", "cwd": "/tmp",
			"activity": "idle", "pinned": true, "lastChangeUnixMs": time.Now().UnixMilli()},
	}})

	screen := h.screen()
	badgeCol := -1
	count := 0
	for _, l := range strings.Split(screen, "\n") {
		before, _, ok := strings.Cut(l, "○ idle")
		if !ok {
			continue
		}
		count++
		bc := textutil.Width(before)
		if badgeCol < 0 {
			badgeCol = bc
		} else if bc != badgeCol {
			t.Fatalf("badge column drifted in mixed view: got %d want %d on row %q", bc, badgeCol, l)
		}
	}
	if count != 5 || badgeCol < 0 {
		t.Fatalf("expected 5 aligned badges in mixed view, got %d:\n%s", count, screen)
	}
	assertTimeRightAligned(t, screen, 5)

	// Narrow mixed view keeps aligned rows at exact terminal width.
	h.m.Update(tea.WindowSizeMsg{Width: 48, Height: 24})
	for _, l := range strings.Split(h.screen(), "\n") {
		if strings.Contains(l, "○ idle") && textutil.Width(l) != 48 {
			t.Fatalf("narrow row width = %d, want 48: %q", textutil.Width(l), l)
		}
	}
}
