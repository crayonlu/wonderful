package app_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
)

type cellRect struct{ left, right, top, bottom int }

func setupApprovalSession(t *testing.T, width, height int) *harness {
	t.Helper()
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	seedSession(h, "s1", "approval-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	return h
}

func resizeScreen(h *harness, width, height int) string {
	h.t.Helper()
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return h.screen()
}

func findCell(t *testing.T, screen, needle string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(screen, "\n") {
		if x := displayColOf(line, needle); x >= 0 {
			return x, y
		}
	}
	t.Fatalf("visible control %q not found on screen:\n%s", needle, screen)
	return -1, -1
}

func findCardRect(t *testing.T, screen string) cellRect {
	t.Helper()
	rect := cellRect{left: 1 << 30, right: -1, top: -1, bottom: -1}
	for y, raw := range strings.Split(screen, "\n") {
		plain := ansi.Strip(raw)
		for _, ch := range []string{"╭", "╰", "│"} {
			if i := strings.Index(plain, ch); i >= 0 {
				if rect.top < 0 {
					rect.top = y
				}
				rect.bottom = y
				if col := textutil.Width(plain[:i]); col < rect.left {
					rect.left = col
				}
			}
		}
		for _, ch := range []string{"╮", "╯", "│"} {
			if i := strings.LastIndex(plain, ch); i >= 0 {
				if col := textutil.Width(plain[:i]) + textutil.Width(ch); col > rect.right {
					rect.right = col
				}
			}
		}
	}
	if rect.top < 0 || rect.right <= rect.left {
		t.Fatalf("modal card borders not found on screen:\n%s", screen)
	}
	return rect
}

func requestThreeOptionPermission(h *harness, id, target string) {
	h.t.Helper()
	h.request("session/request_permission", fmt.Sprintf("%q", "req-"+id), map[string]any{
		"sessionId": "s1",
		"toolCall": map[string]any{
			"toolCallId": "tc-" + id,
			"title":      "run command",
			"kind":       "execute",
			"rawInput":   target,
		},
		"options": []any{
			map[string]any{"optionId": "allow-once", "kind": "allow_once", "name": "Allow once"},
			map[string]any{"optionId": "allow-always", "kind": "allow_always", "name": "Allow always"},
			map[string]any{"optionId": "reject-once", "kind": "reject_once", "name": "Reject once"},
		},
		"_meta": map[string]any{
			"com.wonderful/interactionId": id,
			"com.wonderful/target":        target,
		},
	})
}

func notifyAskModal(h *harness, id, question string, multi bool) {
	h.t.Helper()
	h.notify("_com.wonderful/interaction/requested", map[string]any{
		"sessionId": "s1",
		"interaction": map[string]any{
			"interactionId": id,
			"sessionId":     "s1",
			"kind":          "ask",
			"payload": map[string]any{
				"questions": []any{map[string]any{
					"id":           "q1",
					"header":       "Target",
					"question":     question,
					"multi_select": multi,
					"options": []any{
						map[string]any{"label": "Alpha"},
						map[string]any{"label": "Beta"},
						map[string]any{"label": "Gamma"},
					},
				}},
			},
		},
	})
}

func notifyPlanText(h *harness, id, planText string) {
	h.t.Helper()
	h.notify("_com.wonderful/interaction/requested", map[string]any{
		"sessionId": "s1",
		"interaction": map[string]any{
			"interactionId": id,
			"sessionId":     "s1",
			"kind":          "plan",
			"payload": map[string]any{
				"planFile": "/tmp/plan.md",
				"planText": planText,
			},
		},
	})
}

func askSelectedLabels(t *testing.T, call rpcCall) []string {
	t.Helper()
	rawAnswers, ok := call.Params["answers"].([]any)
	if !ok || len(rawAnswers) == 0 {
		return nil
	}
	first, ok := rawAnswers[0].(map[string]any)
	if !ok {
		return nil
	}
	rawSel, ok := first["selected"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(rawSel))
	for _, v := range rawSel {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func clickPermissionOption(t *testing.T, h *harness, label, wantOptionID string) {
	t.Helper()
	screen := h.screen()
	x, y := findCell(t, screen, label)
	clickAt(h, x+2, y)

	res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
	if len(res) == 0 {
		after := h.screen()
		if !strings.Contains(after, "▌ "+label) {
			t.Fatalf("clicking visible %q at (%d,%d) neither selected nor resolved it:\n%s", label, x+2, y, after)
		}
		x2, y2 := findCell(t, after, label)
		clickAt(h, x2+2, y2)
		res = h.rpc.callsOf("_com.wonderful/interaction/resolve")
	}
	if len(res) != 1 || res[0].Params["optionId"] != wantOptionID {
		t.Fatalf("clicking %q resolved %+v, want optionId=%s", label, res, wantOptionID)
	}
}

func TestPermissionMouseTargetMatchesVisibleControl(t *testing.T) {
	t.Run("click_unselected_reject", func(t *testing.T) {
		h := setupApprovalSession(t, 100, 30)
		requestThreeOptionPermission(h, "perm-unselected", "rm -rf /tmp/cache")
		clickPermissionOption(t, h, "3) Reject once", "reject-once")
	})

	t.Run("click_keyboard_selected_reject", func(t *testing.T) {
		h := setupApprovalSession(t, 100, 30)
		requestThreeOptionPermission(h, "perm-kb-sel", "rm -rf /tmp/cache")

		h.key("down")
		h.key("down")
		if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
			t.Fatalf("keyboard selection prematurely resolved permission (%d calls)", n)
		}
		screen := h.screen()
		if !strings.Contains(screen, "▌ 3) Reject once") {
			t.Fatalf("keyboard down did not highlight '3) Reject once':\n%s", screen)
		}
		x, y := findCell(t, screen, "3) Reject once")
		clickAt(h, x+2, y)

		res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
		if len(res) != 1 || res[0].Params["optionId"] != "reject-once" {
			t.Fatalf("clicking highlighted '3) Reject once' resolved %+v, want optionId=reject-once", res)
		}
	})

	t.Run("click_after_responsive_resize", func(t *testing.T) {
		h := setupApprovalSession(t, 140, 36)
		requestThreeOptionPermission(h, "perm-resize", "git status")
		_ = h.screen()
		_ = resizeScreen(h, 56, 20)
		clickPermissionOption(t, h, "2) Allow always", "allow-always")
	})
}

func TestPermissionEscapeAndBackdropNeverApprove(t *testing.T) {
	cases := []struct {
		name string
		act  func(t *testing.T, h *harness, screen string, card cellRect)
	}{
		{"escape_key", func(_ *testing.T, h *harness, _ string, _ cellRect) { h.key("esc") }},
		{"top_backdrop", func(_ *testing.T, h *harness, _ string, _ cellRect) { clickAt(h, 1, 1) }},
		{"left_backdrop_same_row_as_allow", func(t *testing.T, h *harness, screen string, card cellRect) {
			_, allowY := findCell(t, screen, "1) Allow once")
			if card.left < 2 {
				t.Fatalf("expected left backdrop gutter, got card=%+v", card)
			}
			clickAt(h, 0, allowY)
		}},
		{"right_backdrop_same_row_as_allow", func(t *testing.T, h *harness, screen string, card cellRect) {
			_, allowY := findCell(t, screen, "1) Allow once")
			if card.right+4 >= 140 {
				t.Fatalf("expected right backdrop gutter, got card=%+v", card)
			}
			clickAt(h, card.right+4, allowY)
		}},
		{"right_backdrop_header_row", func(t *testing.T, h *harness, screen string, card cellRect) {
			_, headY := findCell(t, screen, "Permission required")
			if card.right+4 >= 140 {
				t.Fatalf("expected right backdrop gutter, got card=%+v", card)
			}
			clickAt(h, card.right+4, headY)
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := setupApprovalSession(t, 140, 36)
			requestThreeOptionPermission(h, "perm-safe-"+tc.name, "rm -rf /tmp/build")
			screen := h.screen()
			card := findCardRect(t, screen)

			// Non-option body click inside card must neither approve nor dismiss.
			cmdX, cmdY := findCell(t, screen, "command:")
			clickAt(h, cmdX+1, cmdY)
			if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
				t.Fatalf("clicking non-option body row inside card resolved permission (%d calls)", n)
			}

			tc.act(t, h, screen, card)
			res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
			if len(res) != 1 {
				t.Fatalf("%s did not reject/dismiss permission (resolve calls=%d):\n%s", tc.name, len(res), h.screen())
			}
			if res[0].Params["optionId"] != "reject-once" {
				t.Fatalf("%s resolved %+v, must reject (never approve)", tc.name, res[0].Params)
			}
		})
	}
}

func TestPermissionLongCommandKeepsOptionsVisibleAndClickable(t *testing.T) {
	longCmd := "sh -c '" + strings.Repeat("echo verify-long-command-wrapping-segment && ", 16) + "true'"
	for _, sz := range []struct{ w, h int }{{100, 30}, {54, 20}} {
		t.Run(fmt.Sprintf("%dx%d", sz.w, sz.h), func(t *testing.T) {
			h := setupApprovalSession(t, sz.w, sz.h)
			requestThreeOptionPermission(h, fmt.Sprintf("perm-long-%dx%d", sz.w, sz.h), longCmd)
			screen := h.screen()
			_, _ = findCell(t, screen, "1) Allow once")
			clickPermissionOption(t, h, "3) Reject once", "reject-once")
		})
	}
}

func TestAskSingleSelectSelectionVsConfirmationAndResize(t *testing.T) {
	h := setupApprovalSession(t, 120, 36)
	notifyAskModal(h, "ask-single", "Pick deployment target", false)
	_ = h.screen()

	// Resize to compact viewport before clicking.
	screen := resizeScreen(h, 56, 20)
	x, y := findCell(t, screen, "Beta")

	// First click on unselected option selects/checks it without submitting.
	clickAt(h, x+1, y)
	if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
		t.Fatalf("first click on unselected Ask option submitted prematurely (%d calls)", n)
	}
	selectedScreen := h.screen()
	if !strings.Contains(selectedScreen, "▌ [x] Beta") {
		t.Fatalf("first click on Beta did not highlight and check it:\n%s", selectedScreen)
	}

	// Second click on the selected option confirms and submits Beta.
	x2, y2 := findCell(t, selectedScreen, "Beta")
	clickAt(h, x2+1, y2)
	res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
	if len(res) != 1 || res[0].Params["outcome"] != "answered" {
		t.Fatalf("second click on Beta did not submit answered: %+v", res)
	}
	if got := strings.Join(askSelectedLabels(t, res[0]), ","); got != "Beta" {
		t.Fatalf("Ask submitted %q, want Beta", got)
	}
}

func TestAskMultiSelectClickTogglesWithoutPrematureSubmit(t *testing.T) {
	h := setupApprovalSession(t, 100, 30)
	notifyAskModal(h, "ask-multi", "Select features to enable", true)
	screen := h.screen()

	// First click on initially highlighted but unchecked option 0 must toggle [x], not submit empty.
	ax, ay := findCell(t, screen, "Alpha")
	clickAt(h, ax+1, ay)
	if res := h.rpc.callsOf("_com.wonderful/interaction/resolve"); len(res) != 0 {
		t.Fatalf("clicking unchecked Alpha in multi-select submitted prematurely: %+v", res)
	}
	afterAlpha := h.screen()
	if !strings.Contains(afterAlpha, "[x] Alpha") {
		t.Fatalf("clicking Alpha did not check it:\n%s", afterAlpha)
	}

	gx, gy := findCell(t, afterAlpha, "Gamma")
	clickAt(h, gx+1, gy)
	if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
		t.Fatalf("clicking Gamma in multi-select submitted prematurely")
	}
	if !strings.Contains(h.screen(), "[x] Gamma") {
		t.Fatalf("clicking Gamma did not check it:\n%s", h.screen())
	}

	h.key("enter")
	res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
	if len(res) != 1 || res[0].Params["outcome"] != "answered" {
		t.Fatalf("Enter did not submit multi-select ask: %+v", res)
	}
	if got := strings.Join(askSelectedLabels(t, res[0]), ","); got != "Alpha,Gamma" {
		t.Fatalf("multi-select submitted %q, want Alpha,Gamma", got)
	}
}

func TestAskEscapeBackdropAndMarkerInQuestion(t *testing.T) {
	t.Run("question_with_checkbox_marker_does_not_shift_targets", func(t *testing.T) {
		h := setupApprovalSession(t, 100, 30)
		notifyAskModal(h, "ask-marker", "Mark [ ] target stage for rollout", false)
		screen := h.screen()

		qx, qy := findCell(t, screen, "Mark [ ]")
		clickAt(h, qx+1, qy)
		if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
			t.Fatalf("clicking question text containing '[ ] ' submitted Ask modal")
		}

		bx, by := findCell(t, h.screen(), "Beta")
		clickAt(h, bx+1, by)
		if !strings.Contains(h.screen(), "▌ [x] Beta") {
			t.Fatalf("clicking Beta with '[ ] ' in question hit wrong target:\n%s", h.screen())
		}
	})

	backdropCases := []struct {
		name string
		act  func(t *testing.T, h *harness, screen string, card cellRect)
	}{
		{"escape_key", func(_ *testing.T, h *harness, _ string, _ cellRect) { h.key("esc") }},
		{"top_backdrop", func(_ *testing.T, h *harness, _ string, _ cellRect) { clickAt(h, 1, 1) }},
		{"left_backdrop_option_row", func(t *testing.T, h *harness, screen string, _ cellRect) {
			_, alphaY := findCell(t, screen, "Alpha")
			clickAt(h, 0, alphaY)
		}},
		{"right_backdrop_option_row", func(t *testing.T, h *harness, screen string, card cellRect) {
			_, alphaY := findCell(t, screen, "Alpha")
			clickAt(h, card.right+4, alphaY)
		}},
		{"right_backdrop_header_row", func(t *testing.T, h *harness, screen string, card cellRect) {
			_, headY := findCell(t, screen, "Question")
			clickAt(h, card.right+4, headY)
		}},
	}
	for _, tc := range backdropCases {
		t.Run(tc.name, func(t *testing.T) {
			h := setupApprovalSession(t, 140, 36)
			notifyAskModal(h, "ask-cancel-"+tc.name, "Confirm rollout?", false)
			screen := h.screen()
			card := findCardRect(t, screen)

			tc.act(t, h, screen, card)
			res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
			if len(res) != 1 || res[0].Params["outcome"] != "cancelled" {
				t.Fatalf("%s resolved %+v, want outcome=cancelled", tc.name, res)
			}
		})
	}
}

func TestPlanMouseSelectionVsConfirmationAndTargets(t *testing.T) {
	t.Run("select_then_confirm_quit", func(t *testing.T) {
		h := setupApprovalSession(t, 100, 30)
		notifyPlanText(h, "plan-quit", "# Plan\n- step one")
		screen := h.screen()

		// Initial focus is FocusPlanPreview: first click on Quit only selects & focuses prompt.
		qx, qy := findCell(t, screen, "3. Quit plan mode")
		clickAt(h, qx+2, qy)
		if res := h.rpc.callsOf("_com.wonderful/interaction/resolve"); len(res) != 0 {
			t.Fatalf("first click on '3. Quit plan mode' submitted prematurely: %+v", res)
		}
		afterFirst := h.screen()
		if !strings.Contains(afterFirst, "▌ 3. Quit plan mode") {
			t.Fatalf("first click on '3. Quit plan mode' did not select it:\n%s", afterFirst)
		}

		// Second click on selected Quit confirms quit (never approve).
		qx2, qy2 := findCell(t, afterFirst, "3. Quit plan mode")
		clickAt(h, qx2+2, qy2)
		res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
		if len(res) != 1 || res[0].Params["decision"] != "quit" {
			t.Fatalf("second click on '3. Quit plan mode' resolved %+v, want decision=quit", res)
		}
	})

	t.Run("request_changes_mouse_two_step", func(t *testing.T) {
		h := setupApprovalSession(t, 100, 30)
		notifyPlanText(h, "plan-changes", "# Plan\n- step one")

		rx, ry := findCell(t, h.screen(), "2. Request changes")
		clickAt(h, rx+2, ry)
		if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
			t.Fatalf("first click on '2. Request changes' resolved prematurely")
		}
		if !strings.Contains(h.screen(), "▌ 2. Request changes") {
			t.Fatalf("first click did not select '2. Request changes':\n%s", h.screen())
		}

		rx2, ry2 := findCell(t, h.screen(), "2. Request changes")
		clickAt(h, rx2+2, ry2)
		if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
			t.Fatalf("entering comment mode should not resolve yet")
		}
		if !strings.Contains(h.screen(), "Comment:") {
			t.Fatalf("second click on '2. Request changes' did not open Comment input:\n%s", h.screen())
		}
		h.runes("add rollback")
		h.key("enter")
		res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
		if len(res) != 1 || res[0].Params["decision"] != "request_changes" || res[0].Params["comment"] != "add rollback" {
			t.Fatalf("request_changes submit = %+v, want comment='add rollback'", res)
		}
	})

	t.Run("comment_row_click_does_not_select_approve", func(t *testing.T) {
		h := setupApprovalSession(t, 100, 30)
		notifyPlanText(h, "plan-comment-click", "# Plan\n- step one")
		h.key("tab")
		h.key("down")
		h.key("enter")

		commentScreen := h.screen()
		cx, cy := findCell(t, commentScreen, "Comment:")
		// Clicking the active Comment: line (which renders cursor glyph '▌') must stay in comment mode.
		clickAt(h, cx+2, cy)
		after := h.screen()
		if strings.Contains(after, "▌ 1. Approve") || !strings.Contains(after, "Comment:") {
			t.Fatalf("clicking Comment: row exited comment mode or selected Approve:\n%s", after)
		}
	})
}

func TestPlanEscapeAndBackdropNeverApprove(t *testing.T) {
	cases := []struct {
		name string
		act  func(t *testing.T, h *harness, screen string, card cellRect)
	}{
		{"escape_from_prompt_approve", func(_ *testing.T, h *harness, _ string, _ cellRect) { h.key("esc") }},
		{"top_backdrop", func(_ *testing.T, h *harness, _ string, _ cellRect) { clickAt(h, 1, 1) }},
		{"left_backdrop_same_row_as_approve", func(t *testing.T, h *harness, screen string, _ cellRect) {
			_, appY := findCell(t, screen, "1. Approve")
			clickAt(h, 0, appY)
		}},
		{"right_backdrop_same_row_as_approve", func(t *testing.T, h *harness, screen string, card cellRect) {
			_, appY := findCell(t, screen, "1. Approve")
			clickAt(h, card.right+4, appY)
		}},
		{"right_backdrop_header_row", func(t *testing.T, h *harness, screen string, card cellRect) {
			_, headY := findCell(t, screen, "Plan review")
			clickAt(h, card.right+4, headY)
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := setupApprovalSession(t, 140, 36)
			notifyPlanText(h, "plan-safe-"+tc.name, "# Plan\n- migrate database")
			h.key("tab") // FocusPlanPrompt with 1. Approve highlighted
			screen := h.screen()
			card := findCardRect(t, screen)

			tc.act(t, h, screen, card)
			if res := h.rpc.callsOf("_com.wonderful/interaction/resolve"); len(res) != 0 {
				t.Fatalf("%s unexpectedly resolved plan modal: %+v", tc.name, res)
			}
			after := h.screen()
			if !strings.Contains(after, "▌ 3. Quit plan mode") {
				t.Fatalf("%s did not park selection on Quit:\n%s", tc.name, after)
			}
		})
	}
}

func TestPlanLongChecklistContentAndResponsiveResize(t *testing.T) {
	t.Run("checklist_in_body_does_not_hit_approve", func(t *testing.T) {
		h := setupApprovalSession(t, 100, 30)
		notifyPlanText(h, "plan-checklist", "# Migration Plan\n- [ ] Write migration script\n- [x] Verify backup")
		screen := h.screen()

		chkX, chkY := findCell(t, screen, "Write migration script")
		clickAt(h, chkX, chkY)
		if res := h.rpc.callsOf("_com.wonderful/interaction/resolve"); len(res) != 0 {
			t.Fatalf("clicking checklist line in plan body resolved plan: %+v", res)
		}
		if strings.Contains(h.screen(), "▌ 1. Approve") {
			t.Fatalf("clicking checklist line in plan body selected Approve:\n%s", h.screen())
		}
	})

	longPlan := strings.Join([]string{
		"# Migration Plan",
		"- [ ] Write migration script",
		"- [x] Verify staging backup",
		"1. Prepare schema changes",
		"2. Backfill historical rows",
		"3. Switch read traffic",
		"4. Drop legacy columns",
		"- extra detail line A",
		"- extra detail line B",
		"- extra detail line C",
		"- extra detail line D",
		"- extra detail line E",
		"- extra detail line F",
		"- extra detail line G",
		"- extra detail line H",
		"- extra detail line I",
	}, "\n")

	for _, sz := range []struct{ w, h int }{{80, 24}, {60, 20}} {
		t.Run(fmt.Sprintf("%dx%d", sz.w, sz.h), func(t *testing.T) {
			h := setupApprovalSession(t, 120, 36)
			notifyPlanText(h, fmt.Sprintf("plan-long-%dx%d", sz.w, sz.h), longPlan)
			_ = h.screen()

			screen := resizeScreen(h, sz.w, sz.h)
			_, _ = findCell(t, screen, "1. Approve")
			_, _ = findCell(t, screen, "2. Request changes")
			qx, qy := findCell(t, screen, "3. Quit plan mode")

			clickAt(h, qx+2, qy)
			if n := h.rpc.callCount("_com.wonderful/interaction/resolve"); n != 0 {
				t.Fatalf("first click on Quit resolved prematurely")
			}
			after := h.screen()
			if !strings.Contains(after, "▌ 3. Quit plan mode") {
				t.Fatalf("first click did not select Quit:\n%s", after)
			}
			qx2, qy2 := findCell(t, after, "3. Quit plan mode")
			clickAt(h, qx2+2, qy2)
			res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
			if len(res) != 1 || res[0].Params["decision"] != "quit" {
				t.Fatalf("second click on Quit resolved %+v, want decision=quit", res)
			}
		})
	}
}
