package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func TestDashboardPalettePolish(t *testing.T) {
	t.Run("search_composer_no_duplicate_label", func(t *testing.T) {
		h := newHarness(t, nil)
		h.ready()
		h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		seedThreeSessions(h)

		h.key("/")
		screen := h.screen()
		if !strings.Contains(screen, "╭ Search ─") {
			t.Fatalf("boxed search composer missing top caption:\n%s", screen)
		}
		if strings.Contains(screen, "Search: ") {
			t.Fatalf("boxed search composer duplicated Search label:\n%s", screen)
		}
		if !strings.Contains(screen, "› ▏Filter sessions…") {
			t.Fatalf("empty search composer missing clean placeholder:\n%s", screen)
		}
		if got := strings.Count(screen, "Search"); got != 1 {
			t.Fatalf("expected Search label once in boxed mode, got %d:\n%s", got, screen)
		}

		h.runes("beta")
		screen = h.screen()
		if !strings.Contains(screen, "╭ Search ─") {
			t.Fatalf("boxed search top caption disappeared while typing:\n%s", screen)
		}
		if strings.Contains(screen, "Search: ") {
			t.Fatalf("boxed search duplicated Search label while typing:\n%s", screen)
		}
		if !strings.Contains(screen, "› beta▏") {
			t.Fatalf("boxed search prompt missing query+caret:\n%s", screen)
		}
		if got := strings.Count(screen, "Search"); got != 1 {
			t.Fatalf("expected Search label once while typing, got %d:\n%s", got, screen)
		}
	})

	t.Run("narrow_dashboard_row_preserves_badge_and_timestamp", func(t *testing.T) {
		h := newHarness(t, nil)
		h.ready()
		now := h.clock.UnixMilli()
		rows := []map[string]any{
			{
				"sessionId":        "s-long",
				"title":            "implement-very-long-database-migration-approval-pipeline",
				"cwd":              "/ws/auth",
				"activity":         "needs_input",
				"pinned":           true,
				"lastTurnSummary":  "waiting for human approval on production schema alter",
				"modelId":          "fake/model",
				"lastChangeUnixMs": now - 120_000,
			},
			{
				"sessionId":        "s-cjk",
				"title":            "实现一个非常长的终端多语言界面布局验证会话标题",
				"cwd":              "/ws/ui",
				"activity":         "needs_input",
				"lastTurnSummary":  "等待确认窄屏截断效果",
				"modelId":          "fake/model",
				"lastChangeUnixMs": now - 300_000,
			},
			{
				"sessionId":        "s-work",
				"title":            "deploy-canary-verification-cluster-rollout-worker",
				"cwd":              "/ws/ops",
				"activity":         "working",
				"lastTurnSummary":  "streaming canary metrics",
				"modelId":          "fake/model",
				"lastChangeUnixMs": now - 60_000,
			},
			{
				"sessionId":        "s-custom",
				"title":            "custom-status-check",
				"cwd":              "/ws/custom",
				"activity":         "rate_limited",
				"modelId":          "fake/model",
				"lastChangeUnixMs": now - 180_000,
			},
		}
		h.rpc.mu.Lock()
		h.rpc.roster = append(h.rpc.roster, rows...)
		h.rpc.mu.Unlock()
		h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{rows[0], rows[1], rows[2], rows[3]}})

		for _, w := range []int{40, 48, 55, 65} {
			h.m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
			screen := h.screen()
			if strings.Contains(screen, "needs_input") {
				t.Fatalf("width=%d leaked raw needs_input enum:\n%s", w, screen)
			}
			if strings.Contains(screen, "rate_limited") {
				t.Fatalf("width=%d leaked raw rate_limited enum:\n%s", w, screen)
			}
			lines := strings.Split(screen, "\n")
			for i, l := range lines {
				if lw := textutil.Width(l); lw != w {
					t.Fatalf("width=%d row %d display width=%d, want %d: %q", w, i, lw, w, l)
				}
			}

			longRow := findRow(screen, "implement-")
			if longRow < 0 {
				t.Fatalf("width=%d missing long title row:\n%s", w, screen)
			}
			if got := lines[longRow]; !strings.Contains(got, "★") || !strings.Contains(got, "● needs input") || !strings.Contains(got, "2m") {
				t.Fatalf("width=%d long row clipped pin/badge/timestamp: %q", w, got)
			}

			cjkRow := findRow(screen, "实现一个")
			if cjkRow < 0 {
				t.Fatalf("width=%d missing CJK title row:\n%s", w, screen)
			}
			if got := lines[cjkRow]; !strings.Contains(got, "● needs input") || !strings.Contains(got, "5m") {
				t.Fatalf("width=%d CJK row clipped badge/timestamp: %q", w, got)
			}

			workRow := findRow(screen, "deploy-")
			if workRow < 0 {
				t.Fatalf("width=%d missing working row:\n%s", w, screen)
			}
			if got := lines[workRow]; !strings.Contains(got, "working") || !strings.Contains(got, "1m") {
				t.Fatalf("width=%d working row clipped badge/timestamp: %q", w, got)
			}

			customRow := findRow(screen, "custom-")
			if customRow >= 0 && !strings.Contains(lines[customRow], "○ rate limited") {
				t.Fatalf("width=%d custom underscore status not humanized: %q", w, lines[customRow])
			}
		}
	})

	t.Run("slash_palette_narrow_truncation_preserves_columns_and_borders", func(t *testing.T) {
		h := newHarness(t, nil)
		h.rpc.mu.Lock()
		h.rpc.skills = []map[string]any{{
			"name":        "super-long-custom-workflow-skill-command",
			"category":    "code",
			"description": "DESC_WIDE_SKILL",
		}}
		h.rpc.mu.Unlock()
		t.Setenv("WF_TUI_SKILLS", "1")
		h.rebuild()
		h.ready()
		seedSession(h, "s1", "narrow-palette", "/tmp", "idle")
		h.m.SelectSession("s1")
		h.runes("/")

		for _, w := range []int{48, 56, 64} {
			h.m.Update(tea.WindowSizeMsg{Width: w, Height: 28})
			screen := h.screen()
			lines := strings.Split(screen, "\n")

			// Verify box borders stay intact and aligned across every palette row.
			topIdx := findRow(screen, "╭")
			if topIdx < 0 {
				t.Fatalf("width=%d slash palette top border missing:\n%s", w, screen)
			}
			headerIdx := findRow(screen, "/ commands")
			if headerIdx < 0 {
				t.Fatalf("width=%d slash palette header missing:\n%s", w, screen)
			}
			var boxBottom int
			for i := headerIdx; i < len(lines); i++ {
				if strings.Contains(lines[i], "╰") {
					boxBottom = i
					break
				}
			}
			if boxBottom <= headerIdx {
				t.Fatalf("width=%d slash palette bottom border missing:\n%s", w, screen)
			}
			topRight := displayColOf(lines[headerIdx-1], "╮")
			if topRight < 0 {
				t.Fatalf("width=%d palette top-right border missing: %q", w, lines[headerIdx-1])
			}
			for i := headerIdx; i < boxBottom; i++ {
				plain := lines[i]
				if lw := textutil.Width(plain); lw != w {
					t.Fatalf("width=%d palette row %d width=%d, want %d: %q", w, i, lw, w, plain)
				}
				rightIdx := strings.LastIndex(plain, "│")
				if rightIdx < 0 || textutil.Width(plain[:rightIdx]) != topRight {
					t.Fatalf("width=%d palette row %d broke right border (want col %d): %q", w, i, topRight, plain)
				}
			}

			// Wide commands (/compact [c] [hint], /rename [title] <name>) must
			// truncate into leftCol so descriptions stay aligned with short commands.
			compactIdx := findRow(screen, "/compact")
			statusIdx := findRow(screen, "/status")
			renameIdx := findRow(screen, "/rename")
			if compactIdx < 0 || statusIdx < 0 || renameIdx < 0 {
				t.Fatalf("width=%d expected /compact, /status, /rename visible:\n%s", w, screen)
			}
			if !strings.Contains(lines[renameIdx], "…") {
				t.Fatalf("width=%d wide /rename command was not truncated: %q", w, lines[renameIdx])
			}
			if w <= 48 && !strings.Contains(lines[compactIdx], "…") {
				t.Fatalf("width=%d wide /compact command was not truncated: %q", w, lines[compactIdx])
			}
			compactDescCol := displayColOf(lines[compactIdx], "Compact")
			statusDescCol := displayColOf(lines[statusIdx], "Show")
			renameDescCol := displayColOf(lines[renameIdx], "Rename")
			if compactDescCol < 0 || statusDescCol < 0 || renameDescCol < 0 {
				t.Fatalf("width=%d missing aligned descriptions (compact=%d status=%d rename=%d):\n%s\n%s\n%s",
					w, compactDescCol, statusDescCol, renameDescCol, lines[compactIdx], lines[statusIdx], lines[renameIdx])
			}
			if compactDescCol != statusDescCol || statusDescCol != renameDescCol {
				t.Fatalf("width=%d wide command spilled into description column: compact=%d status=%d rename=%d\n%s\n%s\n%s",
					w, compactDescCol, statusDescCol, renameDescCol, lines[compactIdx], lines[statusIdx], lines[renameIdx])
			}
		}

		// Also verify an ultra-wide custom skill command truncates its own name cleanly.
		h.runes("super")
		for _, w := range []int{48, 56, 64} {
			h.m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
			screen := h.screen()
			lines := strings.Split(screen, "\n")
			skillIdx := findRow(screen, "/super-long")
			if skillIdx < 0 {
				t.Fatalf("width=%d filtered wide skill missing:\n%s", w, screen)
			}
			if !strings.Contains(lines[skillIdx], "…") || !strings.Contains(lines[skillIdx], "DESC_WIDE") {
				t.Fatalf("width=%d filtered wide skill did not truncate left column while keeping description: %q", w, lines[skillIdx])
			}
			if lw := textutil.Width(lines[skillIdx]); lw != w {
				t.Fatalf("width=%d filtered skill row width=%d, want %d: %q", w, lw, w, lines[skillIdx])
			}
		}
	})

	t.Run("accent_cursor_bar_consistent_across_palettes_and_history", func(t *testing.T) {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
		t.Setenv("FORCE_COLOR", "")
		t.Setenv("NO_COLOR", "")
		t.Setenv("WF_THEME", "")

		ws := t.TempDir()
		if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("# hi\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		h := newHarness(t, func(r *fakeRPC) {
			r.setHandler("session/prompt", func(map[string]any) any {
				return map[string]any{"stopReason": "end_turn"}
			})
		})
		installPickerHandler(h)
		h.ready()
		h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		seedSession(h, "s1", "accent-bars", ws, "idle")
		h.m.SelectSession("s1")

		th := theme.Terminal()
		accentBar := th.Style("accent").Bold(true).Render("▌ ")
		if !strings.Contains(accentBar, colorFG(th.Accent)) {
			t.Fatalf("sanity: accentBar %q missing accent color %s", accentBar, th.Accent)
		}

		checkAccentBar := func(name string) {
			t.Helper()
			raw := rawScreen(h)
			if !strings.Contains(raw, accentBar) {
				t.Fatalf("%s missing accent-styled cursor bar %q\nplain:\n%s", name, accentBar, ansi.Strip(raw))
			}
		}

		// 1. Slash palette
		h.runes("/")
		checkAccentBar("renderSlashPalette")
		h.key("esc")

		// 2. Arg palette
		h.runes("/model ")
		checkAccentBar("renderArgPalette")
		h.key("esc")
		for range "/model " {
			h.key("backspace")
		}

		// 3. @ file palette
		h.runes("@RE")
		checkAccentBar("renderAtPalette")
		h.key("esc")
		for range "@RE" {
			h.key("backspace")
		}

		// 4. History overlay
		h.runes("HISTORY_ACCENT_ITEM")
		h.key("enter")
		h.key("up")
		checkAccentBar("renderHistoryOverlay")
		h.key("esc")

		// Mono mode stays completely free of ANSI escapes across palettes & history.
		t.Setenv("NO_COLOR", "1")
		t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "mono.toml"))
		h.rebuild()
		installPickerHandler(h)
		h.ready()
		seedSession(h, "s2", "mono-bars", ws, "idle")
		h.m.SelectSession("s2")
		h.runes("/model ")
		if strings.Contains(rawScreen(h), "\x1b") {
			t.Fatalf("mono arg palette emitted ANSI escapes")
		}
		h.key("esc")
		for range "/model " {
			h.key("backspace")
		}
		h.runes("MONO_HIST")
		h.key("enter")
		h.key("up")
		if strings.Contains(rawScreen(h), "\x1b") {
			t.Fatalf("mono history overlay emitted ANSI escapes")
		}
	})
}
