// Package subagents implements the subagent activity cards and the read-only
// child-session interactions (issue 0830). Child sessions never accept a
// prompt; only session/cancel is allowed, and only when the child declared the
// cancel capability.
package subagents

import (
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/tui/reducer"
)

// ActionKind is what a key/input resolves to.
type ActionKind int

const (
	ActionNone ActionKind = iota
	ActionPrompt
	ActionCancel
)

// Action is one protocol intent.
type Action struct {
	Kind      ActionKind
	SessionID string
	Text      string
}

// Submit resolves an input submission for a session. A child session is
// read-only and never produces a prompt action.
func Submit(sm *reducer.SessionModel, input string) []Action {
	if sm == nil || sm.IsChild || strings.TrimSpace(input) == "" {
		return nil
	}
	return []Action{{Kind: ActionPrompt, SessionID: sm.SessionID, Text: input}}
}

// Cancel resolves the "cancel child subagent" shortcut. It is only available
// when the parent's subagent view declared capabilities.cancel.
func Cancel(parent *reducer.SessionModel, childID string) (Action, bool) {
	if parent == nil || childID == "" {
		return Action{}, false
	}
	v, ok := parent.Subagents[childID]
	if !ok || !v.HasCancelCap {
		return Action{}, false
	}
	return Action{Kind: ActionCancel, SessionID: childID}, true
}

// Back returns the parent session id when the active session is a child
// (multi-level nesting walks up one level per call).
func Back(sm *reducer.SessionModel) string {
	if sm == nil || !sm.IsChild {
		return ""
	}
	return sm.ParentSessionID
}

// StateGlyph renders the ACP subagent state as a status glyph.
func StateGlyph(state string) string {
	switch state {
	case "running":
		return "◌"
	case "requires_action":
		return "● needs input"
	case "idle":
		return "○"
	default:
		return "? unknown"
	}
}

// RenderCard renders one subagent line for the parent transcript.
func RenderCard(v reducer.SubagentView) string {
	title := v.Title
	if title == "" {
		title = v.ID
	}
	glyph := StateGlyph(v.State)
	label := stateLabel(v.State)
	line := glyph + " " + title
	if v.Description != "" {
		line += " · " + v.Description
	}
	if !strings.Contains(glyph, label) {
		line += "  [" + label + "]"
	}
	if v.StopReason != "" {
		line += " (" + v.StopReason + ")"
	}
	return line
}

func stateLabel(state string) string {
	switch state {
	case "running":
		return "running"
	case "requires_action":
		return "needs input"
	case "idle":
		return "idle"
	default:
		return "unknown"
	}
}

// RenderChildBanner is the read-only banner shown at the top of a child
// session detail view. Action hints live once in the footer action bar.
func RenderChildBanner(sm *reducer.SessionModel, v *reducer.SubagentView) string {
	if sm == nil || !sm.IsChild {
		return ""
	}
	banner := fmt.Sprintf("child session %s (read-only observer)", sm.SessionID)
	if v != nil && v.Title != "" {
		banner += " · " + v.Title
	}
	return banner
}
