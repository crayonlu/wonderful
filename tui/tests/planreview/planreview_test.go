package planreview_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func TestPlanReviewEmptyPlaceholderAndLabel(t *testing.T) {
	m := planreview.PlanReviewModalModel{PlanText: "  \n\t\n"}
	out := planreview.RenderPlanReview(m, 100, 30, theme.Terminal())
	lines := strings.Split(out, "\n")
	if len(lines) != 30 {
		t.Fatalf("rendered %d lines, want 30", len(lines))
	}
	for i, l := range lines {
		if w := textutil.Width(l); w > 100 {
			t.Fatalf("line %d width %d > 100", i, w)
		}
	}
	if !strings.Contains(out, "No plan written") {
		t.Fatalf("empty plan missing placeholder:\n%s", out)
	}
	for _, want := range []string{"Approve", "Request changes", "Quit plan mode"} {
		if !strings.Contains(out, want) {
			t.Fatalf("placeholder missing option %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Waiting") {
		t.Fatalf("empty plan renders a misleading waiting state:\n%s", out)
	}
	if got := planreview.StatusLabel(false); got != "No plan written: approve or request changes" {
		t.Fatalf("StatusLabel(false) = %q", got)
	}
	if !strings.Contains(out, planreview.StatusLabel(false)) {
		t.Fatalf("status label missing from render:\n%s", out)
	}
	if planreview.HasPlan(" \n\t") {
		t.Fatal("whitespace plan reported as present")
	}

	m2 := planreview.PlanReviewModalModel{PlanText: "# Plan\n\n- step one\n- step two"}
	out2 := planreview.RenderPlanReview(m2, 80, 20, theme.Terminal())
	if !strings.Contains(out2, "Plan ready for review") || !strings.Contains(out2, "- step one") {
		t.Fatalf("non-empty plan render = \n%s", out2)
	}
}

func TestPlanReviewFocusTransitions(t *testing.T) {
	m := planreview.PlanReviewModalModel{PlanText: "# Plan"}
	if m.Focus != planreview.FocusPlanPreview {
		t.Fatalf("initial focus = %v, want preview", m.Focus)
	}
	var d *planreview.PlanDecision

	// Preview --Tab--> Prompt.
	m, d = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyTab})
	if d != nil || m.Focus != planreview.FocusPlanPrompt {
		t.Fatalf("after Tab: focus=%v decision=%v", m.Focus, d)
	}
	// Prompt: Down selects "Request changes" (index 1), Enter enters Comment.
	m, d = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyDown})
	if d != nil || m.Selected != 1 {
		t.Fatalf("after Down: selected=%d decision=%v", m.Selected, d)
	}
	m, d = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyEnter})
	if d != nil || m.Focus != planreview.FocusPlanComment {
		t.Fatalf("after Enter: focus=%v decision=%v", m.Focus, d)
	}
	// Empty comment must not submit.
	m, d = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyEnter})
	if d != nil {
		t.Fatalf("empty comment submitted a decision: %+v", d)
	}
	if m.Hint == "" {
		t.Fatal("empty comment produced no hint")
	}
	// Type a comment, then Esc returns to Prompt without submitting.
	for _, r := range "把数据库换成 SQLite" {
		m, _ = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyChar, Char: r})
	}
	m, d = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyEsc})
	if d != nil || m.Focus != planreview.FocusPlanPrompt {
		t.Fatalf("Esc from comment: focus=%v decision=%v", m.Focus, d)
	}
	// Re-enter Comment (draft kept) and submit with Enter.
	m, _ = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyEnter})
	if m.Focus != planreview.FocusPlanComment {
		t.Fatalf("re-enter comment focus = %v", m.Focus)
	}
	m, d = planreview.HandleKey(m, planreview.Key{Kind: planreview.KeyEnter})
	if d == nil || d.Decision != "request_changes" || !strings.Contains(d.Comment, "SQLite") {
		t.Fatalf("request_changes decision = %+v", d)
	}

	// Approve path: Prompt + Enter on index 0 emits approve.
	m2 := planreview.PlanReviewModalModel{PlanText: "# P", Focus: planreview.FocusPlanPrompt}
	m2, d = planreview.HandleKey(m2, planreview.Key{Kind: planreview.KeyEnter})
	if d == nil || d.Decision != "approve" {
		t.Fatalf("approve decision = %+v", d)
	}

	// Esc never approves/quits by itself: it parks the cursor on Quit.
	m3 := planreview.PlanReviewModalModel{PlanText: "# P", Focus: planreview.FocusPlanPrompt}
	m3, d = planreview.HandleKey(m3, planreview.Key{Kind: planreview.KeyEsc})
	if d != nil {
		t.Fatalf("Esc emitted a decision: %+v", d)
	}
	if m3.Focus != planreview.FocusPlanPrompt || m3.Selected != 2 {
		t.Fatalf("Esc did not park on Quit: focus=%v selected=%d", m3.Focus, m3.Selected)
	}
	m3, d = planreview.HandleKey(m3, planreview.Key{Kind: planreview.KeyEnter})
	if d == nil || d.Decision != "quit" {
		t.Fatalf("quit decision = %+v", d)
	}
	// A closed modal ignores later keys.
	if _, d = planreview.HandleKey(m3, planreview.Key{Kind: planreview.KeyEnter}); d != nil {
		t.Fatalf("closed modal emitted a second decision: %+v", d)
	}
}
