package wfrun

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// ACP permission option kinds (<https://agentclientprotocol.com/protocol/v1/tool-calls>,
// retrieved 2026-12-27).
const (
	KindAllowOnce    = "allow_once"
	KindAllowAlways  = "allow_always"
	KindRejectOnce   = "reject_once"
	KindRejectAlways = "reject_always"
)

// PermissionOption is one ACP PermissionOption.
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// PermissionDecision is the selected outcomeId or "cancelled".
type PermissionDecision struct {
	Outcome  string `json:"outcome"` // "selected" or "cancelled"
	OptionID string `json:"optionId,omitempty"`
}

// PermissionPrompt is the protocol-neutral request handed to a session's
// interaction registry, which turns it into ACP session/request_permission.
type PermissionPrompt struct {
	SessionID  string             `json:"sessionId"`
	Ticket     uint64             `json:"ticket"`
	ToolCallID string             `json:"toolCallId"`
	Kind       string             `json:"kind"`     // wfcore ActionKind
	ToolKind   string             `json:"toolKind"` // ACP ToolKind
	Target     string             `json:"target"`
	Title      string             `json:"title"`
	Options    []PermissionOption `json:"options"`
	Scope      string             `json:"scope"` // remember scope shown to human
}

// ACPToolKind maps wonderful action kinds onto official ACP ToolKind values.
func ACPToolKind(actionKind string) string {
	switch actionKind {
	case string(wfcore.ActionFsWrite), string(wfcore.ActionFsEdit):
		return "edit"
	case string(wfcore.ActionShellRun):
		return "execute"
	case string(wfcore.ActionNetEgress):
		return "fetch"
	default:
		return "other"
	}
}

// PermissionScope is the exact directory/target an "always" decision covers.
func PermissionScope(actionKind, target string) string {
	if actionKind == string(wfcore.ActionFsWrite) || actionKind == string(wfcore.ActionFsEdit) {
		return filepath.Dir(target) + string(filepath.Separator) + "*"
	}
	return target
}

// PermissionOptions builds the ACP option list. allow-always / reject-always
// are only offered when memory is permitted, and their name states scope.
func PermissionOptions(actionKind, target string, allowMemory bool) []PermissionOption {
	opts := []PermissionOption{
		{OptionID: "allow-once", Name: "Allow once", Kind: KindAllowOnce},
		{OptionID: "reject-once", Name: "Reject", Kind: KindRejectOnce},
	}
	if allowMemory {
		scope := PermissionScope(actionKind, target)
		opts = append(opts,
			PermissionOption{OptionID: "allow-always", Name: "Allow always for " + scope, Kind: KindAllowAlways},
			PermissionOption{OptionID: "reject-always", Name: "Reject always for " + scope, Kind: KindRejectAlways},
		)
	}
	return opts
}

// ApprovalMemory is per-session remembered decisions owned by the agent
// (ACP: "The Agent owns remembered decisions"), never shared across sessions.
type ApprovalMemory struct {
	mu      sync.Mutex
	allow   map[string]bool // scope prefix / exact target
	deny    map[string]bool
	allowed bool
}

func NewApprovalMemory(allowRemember bool) *ApprovalMemory {
	return &ApprovalMemory{
		allow: map[string]bool{}, deny: map[string]bool{}, allowed: allowRemember,
	}
}

// Match checks whether target is already decided by a prior always-choice.
// Filesystem directory scopes only match direct children of that directory,
// never parent or sibling directories.
func (m *ApprovalMemory) Match(actionKind, target string) (wfcore.Answer, bool) {
	if m == nil || !m.allowed {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deny[scopeKey(actionKind, target)] || m.deny[target] {
		return wfcore.AnswerNo, true
	}
	if m.allow[scopeKey(actionKind, target)] || m.allow[target] {
		return wfcore.AnswerYes, true
	}
	// Directory containment for fs_write / fs_edit scopes.
	if actionKind == string(wfcore.ActionFsWrite) || actionKind == string(wfcore.ActionFsEdit) {
		dir := filepath.Dir(target)
		if m.allow[dir+string(filepath.Separator)+"*"] {
			return wfcore.AnswerYes, true
		}
		if m.deny[dir+string(filepath.Separator)+"*"] {
			return wfcore.AnswerNo, true
		}
	}
	return "", false
}

func scopeKey(actionKind, target string) string {
	return PermissionScope(actionKind, target)
}

func (m *ApprovalMemory) remember(actionKind, target string, allow bool) {
	if m == nil || !m.allowed {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if allow {
		m.allow[PermissionScope(actionKind, target)] = true
	} else {
		m.deny[PermissionScope(actionKind, target)] = true
	}
}

// ACPPermissionBridge adapts a transport's permission request function into a
// session-scoped approver with ACP optionKind semantics. Unknown optionIds and
// cancelled outcomes never approve the tool.
type ACPPermissionBridge struct {
	Memory     *ApprovalMemory
	AllowThink bool
	Ask        func(ctx context.Context, prompt PermissionPrompt) (PermissionDecision, error)
}

// Approver returns a SessionSeams.Approver closure for OpenSessionRuntime.
func (b *ACPPermissionBridge) Approver() func(ctx context.Context, sessionID string, ticket uint64, kind, target, toolCallID string) (wfcore.Answer, error) {
	return b.ApproveForSession
}

func (b *ACPPermissionBridge) ApproveForSession(ctx context.Context, sessionID string, ticket uint64, kind, target, toolCallID string) (wfcore.Answer, error) {
	if ans, ok := b.Memory.Match(kind, target); ok {
		return ans, nil
	}
	prompt := PermissionPrompt{
		SessionID: sessionID, Ticket: ticket, ToolCallID: toolCallID, Kind: kind,
		ToolKind: ACPToolKind(kind), Target: target, Title: kind + " " + target,
		Options: PermissionOptions(kind, target, b.Memory != nil && b.Memory.allowed),
		Scope:   PermissionScope(kind, target),
	}
	for {
		dec, err := b.Ask(ctx, prompt)
		if err != nil {
			return wfcore.AnswerNo, err
		}
		if dec.Outcome == "cancelled" {
			return wfcore.AnswerNo, nil
		}
		switch dec.OptionID {
		case "allow-once":
			return wfcore.AnswerYes, nil
		case "reject-once":
			return wfcore.AnswerNo, nil
		case "allow-always":
			if b.Memory != nil && b.Memory.allowed {
				b.Memory.remember(kind, target, true)
				return wfcore.AnswerYes, nil
			}
		case "reject-always":
			if b.Memory != nil && b.Memory.allowed {
				b.Memory.remember(kind, target, false)
				return wfcore.AnswerNo, nil
			}
		}
		// Unknown or disallowed optionId: do not approve and do not close the
		// pending prompt; ask the transport again (it reports -32602 to the
		// caller that submitted the invalid optionId).
		if err := ctx.Err(); err != nil {
			return wfcore.AnswerNo, err
		}
	}
}
