package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func newFilterJourneyHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/new", func(map[string]any) any {
			return map[string]any{"sessionId": "s-accidental-new"}
		})
		r.setHandler("session/prompt", func(map[string]any) any { return map[string]any{} })
	})
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seedFilterJourneyRoster(h)
	return h
}

func seedFilterJourneyRoster(h *harness) {
	h.t.Helper()
	now := h.clock.UnixMilli()
	sessions := []struct {
		id, title, cwd, activity, summary string
		ageMS                             int64
	}{
		{"s-need", "auth-approval", "/ws/auth", "needs_input", "approve db migration", 60_000},
		{"s-work", "deploy-pipeline", "/ws/ops", "working", "running canary checks", 10_000},
		{"s-idle1", "alpha-api", "/ws/api", "idle", "refactored handlers", 120_000},
		{"s-idle2", "beta-billing", "/ws/billing", "idle", "invoice webhook fix", 180_000},
		{"s-inact", "legacy-cleanup", "/ws/legacy", "inactive", "archived cron scripts", 86_400_000},
	}
	for _, s := range sessions {
		row := map[string]any{
			"sessionId": s.id, "title": s.title, "cwd": s.cwd,
			"activity": s.activity, "lastTurnSummary": s.summary,
			"modelId": "fake/model", "lastChangeUnixMs": now - s.ageMS,
		}
		h.rpc.mu.Lock()
		h.rpc.roster = append(h.rpc.roster, row)
		h.rpc.mu.Unlock()
		h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	}
}

func highlightedDashboardLine(screen string) string {
	for _, line := range strings.Split(screen, "\n") {
		if idx := strings.Index(line, "▌ "); idx >= 0 {
			return strings.TrimSpace(line[idx+len("▌ "):])
		}
	}
	return ""
}

func isQuitCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func assertNoAccidentalSessionOrPrompt(t *testing.T, h *harness, step string) {
	t.Helper()
	if calls := h.rpc.callsOf("session/new"); len(calls) != 0 {
		t.Fatalf("%s: unexpected session/new call(s): %+v", step, calls)
	}
	if calls := h.rpc.callsOf("session/prompt"); len(calls) != 0 {
		t.Fatalf("%s: unexpected session/prompt call(s): %+v", step, calls)
	}
}

func assertOpenedSession(t *testing.T, h *harness, wantSID, step string) {
	t.Helper()
	st := h.m.State()
	if st.View != reducer.ViewSession || st.ActiveSessionID != wantSID {
		t.Fatalf("%s: got view=%v active=%q, want ViewSession %q\n%s",
			step, st.View, st.ActiveSessionID, wantSID, h.screen())
	}
	loads := h.rpc.callsOf("session/load")
	if len(loads) == 0 || loads[len(loads)-1].Params["sessionId"] != wantSID {
		t.Fatalf("%s: session/load did not target %q: %+v", step, wantSID, loads)
	}
	assertNoAccidentalSessionOrPrompt(t, h, step)
}

func assertHighlightedRow(t *testing.T, h *harness, wantTitle, step string) {
	t.Helper()
	got := highlightedDashboardLine(h.screen())
	if !strings.HasPrefix(got, wantTitle) {
		t.Fatalf("%s: highlighted row = %q, want prefix %q\n%s",
			step, got, wantTitle, h.screen())
	}
}

func TestDashboardFilterMatchAndNavigateMultipleSessions(t *testing.T) {
	t.Run("match_by_summary_state_inactive_and_case", func(t *testing.T) {
		h := newFilterJourneyHarness(t)

		h.key("/")
		h.runes("CANARY")
		screen := h.screen()
		if !strings.Contains(screen, "deploy-pipeline") {
			t.Fatalf("summary filter missed deploy-pipeline:\n%s", screen)
		}
		for _, hidden := range []string{"auth-approval", "alpha-api", "beta-billing", "legacy-cleanup"} {
			if strings.Contains(screen, hidden) {
				t.Fatalf("summary filter should exclude %q:\n%s", hidden, screen)
			}
		}
		h.key("esc")
		h.key("esc")

		h.key("/")
		h.runes("state:idle")
		screen = h.screen()
		if !strings.Contains(screen, "alpha-api") || !strings.Contains(screen, "beta-billing") {
			t.Fatalf("state:idle filter missing idle sessions:\n%s", screen)
		}
		if strings.Contains(screen, "auth-approval") || strings.Contains(screen, "deploy-pipeline") {
			t.Fatalf("state:idle filter included non-idle sessions:\n%s", screen)
		}
		h.key("esc")
		h.key("esc")

		// Filtering suspends default inactive collapse; Esc clear re-collapses it.
		h.key("/")
		h.runes("legacy")
		if !strings.Contains(h.screen(), "legacy-cleanup") {
			t.Fatalf("filter did not reveal collapsed inactive session:\n%s", h.screen())
		}
		h.key("esc")
		h.key("esc")
		screen = h.screen()
		if strings.Contains(screen, "legacy-cleanup") {
			t.Fatalf("clearing filter did not re-collapse inactive session:\n%s", screen)
		}
		for _, visible := range []string{"auth-approval", "deploy-pipeline", "alpha-api", "beta-billing"} {
			if !strings.Contains(screen, visible) {
				t.Fatalf("clearing filter lost active session %q:\n%s", visible, screen)
			}
		}
		assertNoAccidentalSessionOrPrompt(t, h, "multi-field filter cycle")
	})

	t.Run("navigate_multi_match_and_open_second_match", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("state:idle")
		h.key("esc") // keep filter active, leave search input

		h.key("down")
		assertHighlightedRow(t, h, "alpha-api", "first Down in filtered idle list")
		h.key("down")
		assertHighlightedRow(t, h, "beta-billing", "second Down in filtered idle list")
		h.key("down")
		assertHighlightedRow(t, h, "alpha-api", "Down wrap within filtered matches")
		h.key("up")
		assertHighlightedRow(t, h, "beta-billing", "Up wrap to second match")

		h.key("enter")
		assertOpenedSession(t, h, "s-idle2", "Enter on second filtered match")
	})

	t.Run("search_typing_n_q_question_never_triggers_shortcuts", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		for _, ch := range []string{"n", "q", "?"} {
			if isQuitCmd(h.m.ApplyKey(keyMsg(ch))) {
				t.Fatalf("typing %q during dashboard search emitted QuitMsg", ch)
			}
		}
		screen := h.screen()
		if h.m.State().View != reducer.ViewDashboard {
			t.Fatalf("typing n/q/? during search left dashboard: view=%v", h.m.State().View)
		}
		if strings.Contains(screen, "Keybindings") {
			t.Fatalf("typing ? during search opened Help modal:\n%s", screen)
		}
		if !strings.Contains(screen, "╭ Search ") || !strings.Contains(screen, "› nq?▏") {
			t.Fatalf("search box dropped n/q/? runes:\n%s", screen)
		}
		assertNoAccidentalSessionOrPrompt(t, h, "typing n/q/? in search")
	})
}

func TestDashboardFilterDirectEnterSelection(t *testing.T) {
	t.Run("enter_while_searching_from_initial_header", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		// Footer advertises "Enter open" while searching.
		h.key("/")
		h.runes("beta")
		h.key("enter")
		assertOpenedSession(t, h, "s-idle2", "Enter directly after /beta from initial state")

		h.m.RunCmd(h.m.ApplyKey(ctrlRune('\\')))
		if strings.Contains(h.screen(), "╭ Search ") {
			t.Fatalf("active search remained open after opening session and returning:\n%s", h.screen())
		}
	})

	t.Run("enter_while_searching_after_prior_bottom_selection", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.selectDashboardRow("beta-billing")
		h.key("/")
		h.runes("alpha")
		h.key("enter")
		assertOpenedSession(t, h, "s-idle1", "Enter directly after /alpha from prior bottom row")
	})

	t.Run("enter_after_esc_closes_search_opens_filtered_match", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.selectDashboardRow("alpha-api")
		h.key("/")
		h.runes("beta")
		h.key("esc") // close search input; filter pill remains
		h.key("enter")
		assertOpenedSession(t, h, "s-idle2", "Enter after Esc closed search with filter active")
	})

	t.Run("down_then_enter_while_searching_closes_search_on_return", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("beta")
		h.key("down")
		h.key("enter")
		assertOpenedSession(t, h, "s-idle2", "Down + Enter while searching /beta")

		h.m.RunCmd(h.m.ApplyKey(ctrlRune('\\')))
		if strings.Contains(h.screen(), "╭ Search ") {
			t.Fatalf("opening filtered session via Down+Enter left Search input active on return:\n%s", h.screen())
		}
	})
}

func TestDashboardFilterEditQueryBackspaceAndSlash(t *testing.T) {
	t.Run("backspace_trims_typo_and_never_deletes_session", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("beta")
		h.key("down")
		assertHighlightedRow(t, h, "beta-billing", "Down while searching /beta")

		h.key("backspace")
		h.key("backspace")
		screen := h.screen()
		if dels := h.rpc.callsOf("session/delete"); len(dels) != 0 {
			t.Fatalf("Backspace during dashboard search deleted a session: %+v", dels)
		}
		if strings.Contains(screen, "Press Delete again") {
			t.Fatalf("Backspace during dashboard search armed session delete:\n%s", screen)
		}
		if !strings.Contains(screen, "╭ Search ") || !strings.Contains(screen, "› be▏") {
			t.Fatalf("Backspace twice did not trim query to \"be\":\n%s", screen)
		}
		assertNoAccidentalSessionOrPrompt(t, h, "Backspace during search")
	})

	t.Run("slash_inside_search_filters_cwd_path", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("ws/billing")
		screen := h.screen()
		if !strings.Contains(screen, "╭ Search ") || !strings.Contains(screen, "› ws/billing▏") {
			t.Fatalf("typing '/' inside active search cleared or corrupted query:\n%s", screen)
		}
		if !strings.Contains(screen, "beta-billing") || strings.Contains(screen, "alpha-api") {
			t.Fatalf("cwd path filter ws/billing did not isolate beta-billing:\n%s", screen)
		}
		assertNoAccidentalSessionOrPrompt(t, h, "cwd path filter")
	})
}

func TestDashboardFilterNoMatchLifecycleAndNoAccidentalNewSession(t *testing.T) {
	t.Run("active_search_no_match_navigation_enter_and_esc_clear", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("zzz-no-match")
		screen := h.screen()
		for _, title := range []string{"auth-approval", "deploy-pipeline", "alpha-api", "beta-billing", "legacy-cleanup"} {
			if strings.Contains(screen, title) {
				t.Fatalf("no-match filter still rendered %q:\n%s", title, screen)
			}
		}

		h.key("down")
		h.key("up")
		if isQuitCmd(h.m.ApplyKey(keyMsg("enter"))) {
			t.Fatal("Enter on no-match active search emitted QuitMsg")
		}
		if h.m.State().View != reducer.ViewDashboard || h.rpc.callCount("session/load") != 0 {
			t.Fatalf("Enter on no-match search left dashboard or loaded session: view=%v loads=%d",
				h.m.State().View, h.rpc.callCount("session/load"))
		}
		assertNoAccidentalSessionOrPrompt(t, h, "no-match active search")

		h.key("esc")
		h.key("esc")
		if !strings.Contains(h.screen(), "alpha-api") || !strings.Contains(h.screen(), "beta-billing") {
			t.Fatalf("Esc clear after no-match did not restore sessions:\n%s", h.screen())
		}
	})

	t.Run("no_match_after_first_esc_does_not_show_empty_state_or_quit_on_q", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("zzz-no-match")
		h.key("esc")

		if strings.Contains(h.screen(), "No active sessions") {
			t.Errorf("filtered zero-match view falsely claimed \"No active sessions\":\n%s", h.screen())
		}
		if isQuitCmd(h.m.ApplyKey(keyMsg("q"))) {
			t.Errorf("q on zero-match filtered dashboard quit TUI despite live sessions")
		}
	})

	t.Run("no_match_after_first_esc_re_searching_with_slash_never_spawns_session", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("zzz-no-match")
		h.key("esc")

		// User starts a new search with "/beta" + Enter; must filter/open, never draft & spawn.
		h.key("/")
		h.runes("beta")
		h.key("enter")
		assertNoAccidentalSessionOrPrompt(t, h, "re-searching /beta after zero-match Esc")
		if !strings.Contains(h.screen(), "beta-billing") && h.m.State().ActiveSessionID != "s-idle2" {
			t.Fatalf("re-searching /beta after zero-match Esc lost beta-billing:\n%s", h.screen())
		}
	})

	t.Run("no_match_after_first_esc_typing_and_enter_never_spawns_session", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("zzz-no-match")
		h.key("esc")

		h.runes("alpha")
		h.key("enter")
		assertNoAccidentalSessionOrPrompt(t, h, "typing + Enter while zero-match filter is active")
		if h.m.State().ActiveSessionID == "s-accidental-new" {
			t.Fatalf("zero-match filtered dashboard spawned accidental session %q", h.m.State().ActiveSessionID)
		}
	})
}

func TestDashboardFilterReturnToActiveRowAndEscClear(t *testing.T) {
	openBetaViaFilter := func(t *testing.T, h *harness) {
		t.Helper()
		h.key("/")
		h.runes("beta")
		h.key("esc")
		h.key("enter")
		assertOpenedSession(t, h, "s-idle2", "open beta-billing via filter")
	}

	t.Run("return_via_esc_and_clear_filter_keeps_active_row", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		openBetaViaFilter(t, h)

		h.key("esc") // prompt -> scrollback
		h.key("esc") // scrollback -> dashboard
		if h.m.State().View != reducer.ViewDashboard {
			t.Fatalf("Esc/Esc did not return to dashboard: view=%v", h.m.State().View)
		}
		assertHighlightedRow(t, h, "beta-billing", "dashboard highlight immediately after return")

		h.key("esc") // clear filter
		screen := h.screen()
		if !strings.Contains(screen, "auth-approval") || !strings.Contains(screen, "beta-billing") {
			t.Fatalf("Esc did not clear filter and restore full roster:\n%s", screen)
		}
		assertHighlightedRow(t, h, "beta-billing", "highlight after Esc clears filter")

		h.key("enter")
		assertOpenedSession(t, h, "s-idle2", "re-open active row after clearing filter")
	})

	t.Run("return_via_ctrl_backslash_and_clear_filter_keeps_active_row", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		openBetaViaFilter(t, h)

		h.m.RunCmd(h.m.ApplyKey(ctrlRune('\\')))
		if h.m.State().View != reducer.ViewDashboard {
			t.Fatalf("Ctrl+\\ did not return to dashboard: view=%v", h.m.State().View)
		}
		assertHighlightedRow(t, h, "beta-billing", "dashboard highlight after Ctrl+\\")

		h.key("esc") // clear filter
		assertHighlightedRow(t, h, "beta-billing", "highlight after Ctrl+\\ + Esc clear")

		h.key("enter")
		assertOpenedSession(t, h, "s-idle2", "re-open active row after Ctrl+\\ + Esc clear")
	})

	t.Run("return_from_filtered_inactive_session_and_clear_filter", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("legacy")
		h.key("esc")
		h.key("enter")
		assertOpenedSession(t, h, "s-inact", "open collapsed inactive session via filter")

		h.m.RunCmd(h.m.ApplyKey(ctrlRune('\\')))
		assertHighlightedRow(t, h, "legacy-cleanup", "return while legacy filter active")

		h.key("esc") // clear filter -> inactive re-collapses cleanly
		if strings.Contains(h.screen(), "legacy-cleanup") {
			t.Fatalf("clearing filter did not re-collapse inactive session:\n%s", h.screen())
		}
		h.key("down")
		if highlightedDashboardLine(h.screen()) == "" {
			t.Fatalf("navigation broken after clearing inactive filter:\n%s", h.screen())
		}
		assertNoAccidentalSessionOrPrompt(t, h, "inactive filter return + clear")
	})

	t.Run("detail_cycle_within_multi_match_filter_wraps_and_returns", func(t *testing.T) {
		h := newFilterJourneyHarness(t)
		h.key("/")
		h.runes("state:idle")
		h.key("esc")
		h.key("down")
		assertHighlightedRow(t, h, "alpha-api", "select first filtered idle row")
		h.key("enter")
		assertOpenedSession(t, h, "s-idle1", "open alpha-api from state:idle filter")

		// ']' should cycle alpha-api -> beta-billing -> alpha-api within the 2 visible matches.
		h.key("]")
		if got := h.m.State().ActiveSessionID; got != "s-idle2" {
			t.Fatalf("first ']' inside state:idle filter active = %q, want s-idle2", got)
		}
		h.key("]")
		if got := h.m.State().ActiveSessionID; got != "s-idle1" {
			t.Fatalf("second ']' inside state:idle filter active = %q, want wrap back to s-idle1", got)
		}

		h.m.RunCmd(h.m.ApplyKey(ctrlRune('\\')))
		assertHighlightedRow(t, h, "alpha-api", "return after filtered detail cycle")
		h.key("esc")
		assertHighlightedRow(t, h, "alpha-api", "highlight after clearing state:idle filter")
		assertNoAccidentalSessionOrPrompt(t, h, "filtered detail cycle + return")
	})
}
