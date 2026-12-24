// Package wfhooks implements hooks.claude-compat (issue 0601): Claude-style
// lifecycle hooks that are fail-open, chain updatedInput, and can block only
// PreToolUse.
package wfhooks

import "strings"

// EventName is one lifecycle hook event.
type EventName string

const (
	PreToolUse         EventName = "PreToolUse"
	PostToolUse        EventName = "PostToolUse"
	PostToolUseFailure EventName = "PostToolUseFailure"
	Notification       EventName = "Notification"
	UserPromptSubmit   EventName = "UserPromptSubmit"
	SessionStart       EventName = "SessionStart"
	SessionEnd         EventName = "SessionEnd"
	Stop               EventName = "Stop"
	StopFailure        EventName = "StopFailure"
	SubagentStart      EventName = "SubagentStart"
	SubagentStop       EventName = "SubagentStop"
	PreCompact         EventName = "PreCompact"
	PostCompact        EventName = "PostCompact"
	TeammateIdle       EventName = "TeammateIdle"
	TaskCreated        EventName = "TaskCreated"
	TaskCompleted      EventName = "TaskCompleted"
	PreModelRequest    EventName = "PreModelRequest"
	PostModelResponse  EventName = "PostModelResponse"
	Interrupt          EventName = "Interrupt"
)

// AllEvents is the closed event set. The first thirteen are Claude's classic
// set; the rest are our extensions.
var AllEvents = []EventName{
	PreToolUse, PostToolUse, PostToolUseFailure, Notification, UserPromptSubmit,
	SessionStart, SessionEnd, Stop, StopFailure, SubagentStart, SubagentStop,
	PreCompact, PostCompact, TeammateIdle, TaskCreated, TaskCompleted,
	PreModelRequest, PostModelResponse, Interrupt,
}

// aliases maps non-obvious spellings (mostly grok's camelCase names) to the
// canonical event.
var aliases = map[string]EventName{
	"beforeshellexecution": PreToolUse,
	"aftertooluse":         PostToolUse,
	"aftershellexecution":  PostToolUse,
	"beforemodelrequest":   PreModelRequest,
	"aftermodelresponse":   PostModelResponse,
	"oninterrupt":          Interrupt,
}

// canonical maps a normalized spelling to its event.
var canonical = func() map[string]EventName {
	m := make(map[string]EventName, len(AllEvents))
	for _, e := range AllEvents {
		m[normalize(string(e))] = e
	}
	return m
}()

// normalize folds case and removes separators, so PascalCase, snake_case and
// camelCase land on the same key.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '_', '-', ' ', '.':
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ParseEvent resolves an event name in any supported spelling.
func ParseEvent(s string) (EventName, bool) {
	key := normalize(s)
	if e, ok := canonical[key]; ok {
		return e, true
	}
	if e, ok := aliases[key]; ok {
		return e, true
	}
	return "", false
}

// Blocking reports whether a deny from this event may stop tool execution. Only
// PreToolUse can; every other event degrades to additional context.
func (e EventName) Blocking() bool { return e == PreToolUse }

// Gating reports whether a deny from this event changes control flow at all:
// PreToolUse stops the call, PreCompact skips the compaction, and Stop asks for
// another turn. Every other event only contributes context.
func (e EventName) Gating() bool { return e == PreToolUse || e == PreCompact || e == Stop }
