package wfapproval

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Policy is the built-in approval strategy. It is pure: Decide neither assigns
// tickets nor blocks. The plugin layer adds the Plugin methods so a policy stays
// a plain value.
type Policy interface {
	Name() string
	Decide(action *wfcore.Action) wfcore.Decision
	OnAnswer(ctx context.Context, ticket uint64, answer wfcore.Answer) error
}

// Allowlist is the preset of actions that skip approval entirely. It is the only
// thing that can let a write run without a human, and it is a pure predicate.
type Allowlist struct {
	Tools    []string
	Paths    []string
	Commands []string
}

// Matches reports whether the action is pre-approved.
func (a *Allowlist) Matches(act wfcore.Action) bool {
	if a == nil {
		return false
	}
	for _, t := range a.Tools {
		if t == act.ToolName {
			return true
		}
	}
	switch act.Kind {
	case wfcore.ActionFsWrite, wfcore.ActionFsEdit:
		for _, p := range a.Paths {
			if globMatch(p, act.Target) {
				return true
			}
		}
	case wfcore.ActionShellRun:
		for _, c := range a.Commands {
			if globMatch(c, act.Target) {
				return true
			}
		}
	}
	return false
}

// globMatch uses doublestar so ** works for paths and commands alike. Windows
// separators are normalized first.
func globMatch(pattern, target string) bool {
	if pattern == target {
		return true
	}
	p := strings.ReplaceAll(pattern, string(filepath.Separator), "/")
	t := strings.ReplaceAll(target, string(filepath.Separator), "/")
	if ok, err := doublestar.Match(p, t); err == nil && ok {
		return true
	}
	return false
}

// Yolo allows everything. It exists for CI and local scratch; it is never the
// default and never in a managed-pinned preset.
type Yolo struct{}

func (Yolo) Name() string { return "approval.yolo" }
func (Yolo) Decide(*wfcore.Action) wfcore.Decision {
	return wfcore.Decision{Kind: wfcore.DecisionAllow}
}
func (Yolo) OnAnswer(_ context.Context, _ uint64, _ wfcore.Answer) error { return nil }

// Ask asks a human before running a write, edit, shell, network or MCP action.
// Without an interactive channel it falls back to HeadlessDefault, which is
// "deny" unless explicitly set to "allow".
type Ask struct {
	Allow           *Allowlist
	HeadlessDefault string // "deny" (default) or "allow"
	Broker          *Broker
	HasTTY          bool
	Seq             atomic.Uint64
	Sink            func(wfcore.CapabilityEvent)
}

func (a *Ask) Name() string { return "approval.ask" }

// Decide is pure. For an Ask it returns the kind without a ticket; the runner
// assigns the ticket and waits.
func (a *Ask) Decide(action *wfcore.Action) wfcore.Decision {
	if a.Allow != nil && a.Allow.Matches(*action) {
		return wfcore.Decision{Kind: wfcore.DecisionAllow}
	}
	if !a.HasTTY || a.Broker == nil {
		if a.HeadlessDefault == "allow" {
			return wfcore.Decision{Kind: wfcore.DecisionAllow}
		}
		return wfcore.Decision{Kind: wfcore.DecisionDeny, Code: wfcore.WF6002,
			Reason: "no interactive approval channel (headless default is deny)"}
	}
	return wfcore.Decision{Kind: wfcore.DecisionAsk}
}

// OnAnswer resolves a pending ticket. Safe to call from another goroutine.
func (a *Ask) OnAnswer(ctx context.Context, ticket uint64, answer wfcore.Answer) error {
	if a.Broker == nil {
		return nil
	}
	if !a.Broker.Resolve(ticket, answer) {
		return &wfcore.WFError{Code: wfcore.WF6003, Op: "approval_ticket",
			Msg: "approval ticket " + strconv.FormatUint(ticket, 10) + " is not open"}
	}
	return nil
}

func (a *Ask) nextTicket() uint64 { return a.Seq.Add(1) }
