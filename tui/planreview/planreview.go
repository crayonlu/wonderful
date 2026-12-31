// Package planreview implements the plan preview & review modal (issue 0826):
// a three-focus state machine (preview, prompt, comment) that emits an explicit
// approve / request_changes / quit decision.
package planreview

import (
	"strings"
)

// PlanReviewFocus is which region of the modal owns keyboard focus.
type PlanReviewFocus int

const (
	FocusPlanPreview PlanReviewFocus = iota
	FocusPlanPrompt
	FocusPlanComment
)

// KeyKind enumerates the abstract keys the modal understands.
type KeyKind int

const (
	KeyChar KeyKind = iota
	KeyUp
	KeyDown
	KeyEnter
	KeyTab
	KeyEsc
	KeyBackspace
)

// Key is one abstract key press.
type Key struct {
	Kind KeyKind
	Char rune
}

// PlanReviewModalModel is the pure modal state.
type PlanReviewModalModel struct {
	InteractionID string
	SessionID     string
	PlanFile      string
	PlanText      string
	Focus         PlanReviewFocus
	Selected      int // 0=Approve 1=Request changes 2=Quit
	CommentDraft  string
	Scroll        int
	Hint          string
	Closed        bool
}

// PlanDecision is the answer to send back to the server.
type PlanDecision struct {
	Decision string // approve | request_changes | quit
	Comment  string
}

// EmptyPlanPlaceholder replaces a blank plan so the modal is never a blank
// screen stuck on "Waiting…" (mirrors Grok EMPTY_PLAN_PLACEHOLDER).
const EmptyPlanPlaceholder = `## No plan written

The plan file is empty. Choose:
- 1. Approve — leave plan mode and implement
- 2. Request changes — send feedback and keep planning
- 3. Quit plan mode — abandon without approval
`

// HasPlan reports whether the plan text has any visible content.
func HasPlan(planText string) bool { return strings.TrimSpace(planText) != "" }

// StatusLabel is the status line for the modal: an explicit "no plan" message
// rather than a misleading generic waiting state.
func StatusLabel(hasPlan bool) string {
	if hasPlan {
		return "Plan ready for review"
	}
	return "No plan written: approve or request changes"
}

// CloseByRemote dismisses the modal after another client resolved it.
func (m *PlanReviewModalModel) CloseByRemote() {
	if m.Closed {
		return
	}
	m.Closed = true
	m.Hint = "Handled by another client"
}

// HandleKey applies one key press. A closed modal ignores keys and never emits
// a second decision.
func HandleKey(m PlanReviewModalModel, key Key) (PlanReviewModalModel, *PlanDecision) {
	if m.Closed {
		return m, nil
	}
	if m.Focus == FocusPlanComment {
		return handleComment(m, key)
	}
	switch key.Kind {
	case KeyUp:
		if m.Focus == FocusPlanPreview {
			if m.Scroll > 0 {
				m.Scroll--
			}
		} else if m.Selected > 0 {
			m.Selected--
		}
	case KeyDown:
		if m.Focus == FocusPlanPreview {
			m.Scroll++
		} else if m.Selected < 2 {
			m.Selected++
		}
	case KeyTab:
		if m.Focus == FocusPlanPreview {
			m.Focus = FocusPlanPrompt
		} else {
			m.Focus = FocusPlanPreview
		}
	case KeyEsc:
		// Esc never approves or quits by itself: park the cursor on Quit so a
		// second Enter is required.
		m.Focus = FocusPlanPrompt
		m.Selected = 2
	case KeyChar:
		if key.Char >= '1' && key.Char <= '3' {
			m.Focus = FocusPlanPrompt
			m.Selected = int(key.Char - '1')
			return choose(m)
		}
	case KeyEnter:
		if m.Focus == FocusPlanPrompt {
			return choose(m)
		}
		m.Focus = FocusPlanPrompt
	}
	return m, nil
}

func choose(m PlanReviewModalModel) (PlanReviewModalModel, *PlanDecision) {
	switch m.Selected {
	case 0:
		m.Closed = true
		return m, &PlanDecision{Decision: "approve"}
	case 1:
		m.Focus = FocusPlanComment
		m.Hint = ""
		return m, nil
	default:
		m.Closed = true
		return m, &PlanDecision{Decision: "quit"}
	}
}

func handleComment(m PlanReviewModalModel, key Key) (PlanReviewModalModel, *PlanDecision) {
	switch key.Kind {
	case KeyChar:
		m.CommentDraft += string(key.Char)
		m.Hint = ""
	case KeyBackspace:
		if r := []rune(m.CommentDraft); len(r) > 0 {
			m.CommentDraft = string(r[:len(r)-1])
		}
	case KeyEsc:
		m.Focus = FocusPlanPrompt
		m.Hint = ""
	case KeyEnter:
		if strings.TrimSpace(m.CommentDraft) == "" {
			m.Hint = "please enter a comment before requesting changes"
			return m, nil
		}
		m.Closed = true
		return m, &PlanDecision{Decision: "request_changes", Comment: m.CommentDraft}
	}
	return m, nil
}
