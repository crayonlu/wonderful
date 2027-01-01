package app_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// Dashboard session rows must align title, status badge, summary, and relative
// timestamp in fixed columns rather than packing each field after the previous
// field's variable-length text.
func TestDashboardSessionRowsAlignInFixedColumns(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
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
			"activity": "idle", "pinned": true, "lastTurnSummary": "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16", "lastChangeUnixMs": now.UnixMilli()},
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

	screen := h.screen()
	var sessionLines []string
	for _, l := range strings.Split(screen, "\n") {
		if strings.Contains(l, "○ idle") {
			sessionLines = append(sessionLines, l)
		}
	}
	if len(sessionLines) != len(rows) {
		t.Fatalf("expected %d session rows, got %d:\n%s", len(rows), len(sessionLines), screen)
	}

	badgeCol := -1
	timeEndCol := -1
	sumCol := -1
	for _, l := range sessionLines {
		before, _, ok := strings.Cut(l, "○ idle")
		if !ok {
			t.Fatalf("row missing ○ idle badge: %q", l)
		}
		bc := textutil.Width(before)
		if badgeCol < 0 {
			badgeCol = bc
		} else if bc != badgeCol {
			t.Fatalf("badge column drifted: got %d want %d on row %q", bc, badgeCol, l)
		}

		trimmed := strings.TrimRight(l, " ")
		endCol := textutil.Width(trimmed)
		if !strings.HasSuffix(trimmed, "now") && !strings.HasSuffix(trimmed, "2m") && !strings.HasSuffix(trimmed, "5m") {
			t.Fatalf("row missing relative timestamp at right edge: %q", l)
		}
		if timeEndCol < 0 {
			timeEndCol = endCol
		} else if endCol != timeEndCol {
			t.Fatalf("timestamp right edge drifted: got %d want %d on row %q", endCol, timeEndCol, l)
		}

		if sumBefore, _, ok := strings.Cut(l, "· "); ok {
			// Only the summary separator (badge gap is plain spaces).
			sc := textutil.Width(sumBefore)
			if sumCol < 0 {
				sumCol = sc
			} else if sc != sumCol {
				t.Fatalf("summary column drifted: got %d want %d on row %q", sc, sumCol, l)
			}
		}
	}
	if sumCol < 0 {
		t.Fatalf("expected LastTurnSummary column to be visible at 120 cols:\n%s", screen)
	}

	// Narrow view must still keep badge and timestamp aligned on every row.
	h.m.Update(tea.WindowSizeMsg{Width: 48, Height: 24})
	screen = h.screen()
	badgeCol = -1
	for _, l := range strings.Split(screen, "\n") {
		if !strings.Contains(l, "○ idle") {
			continue
		}
		before, _, _ := strings.Cut(l, "○ idle")
		bc := textutil.Width(before)
		if badgeCol < 0 {
			badgeCol = bc
		} else if bc != badgeCol {
			t.Fatalf("narrow badge column drifted: got %d want %d on row %q", bc, badgeCol, l)
		}
		if textutil.Width(l) != 48 {
			t.Fatalf("narrow row width = %d, want 48: %q", textutil.Width(l), l)
		}
	}
}
