package wfapproval

import (
	"context"
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Guard returns the registry guard that enforces the policy. It runs before any
// tool handle is touched, so an asked or denied action never reaches the
// filesystem or a shell.
func Guard(p Policy, sink func(wfcore.CapabilityEvent)) func(context.Context, wfcore.ToolCall, wfcore.Tool) error {
	emit := func(ev wfcore.CapabilityEvent) {
		if sink != nil {
			sink(ev)
		}
	}
	return func(ctx context.Context, call wfcore.ToolCall, tool wfcore.Tool) error {
		action, ok := classify(call)
		if !ok {
			return nil
		}
		dec := p.Decide(&action)
		switch dec.Kind {
		case wfcore.DecisionAllow:
			emit(wfcore.ApprovalResolved{Decision: "allow"})
			return nil
		case wfcore.DecisionDeny:
			emit(wfcore.ApprovalDenied{Kind: string(action.Kind), Target: action.Target,
				ToolCallID: action.ToolCallID, Reason: dec.Reason})
			return denyErr(action, dec)
		case wfcore.DecisionAsk:
			return askAndWait(ctx, p, action, emit)
		}
		return nil
	}
}

// askAndWait opens a ticket, emits the pending event, and blocks until the
// answer lands, the context ends, or the channel closes.
func askAndWait(ctx context.Context, p Policy, action wfcore.Action,
	emit func(wfcore.CapabilityEvent)) error {
	asker, ok := p.(*Ask)
	if !ok || asker.Broker == nil {
		return denyErr(action, wfcore.Decision{Kind: wfcore.DecisionDeny, Code: wfcore.WF6002,
			Reason: "no interactive approval channel"})
	}
	ticket, ch := asker.Broker.Open()
	emit(wfcore.ApprovalRequested{Ticket: ticket, Kind: string(action.Kind),
		Target: action.Target, ToolCallID: action.ToolCallID})

	answer, open, _ := asker.Broker.wait(ctx, ticket, ch)
	if !open {
		emit(wfcore.ApprovalResolved{Ticket: ticket, Decision: "deny"})
		return &wfcore.WFError{Code: wfcore.WF6003, Op: "approval_channel_closed",
			Msg:  "approval channel closed before an answer for " + string(action.Kind) + " " + action.Target,
			Hint: "the run was cancelled or the frontend disconnected"}
	}
	if answer == wfcore.AnswerYes {
		emit(wfcore.ApprovalResolved{Ticket: ticket, Decision: "allow", Answer: "yes"})
		return nil
	}
	emit(wfcore.ApprovalResolved{Ticket: ticket, Decision: "deny", Answer: "no"})
	return denyErr(action, wfcore.Decision{Kind: wfcore.DecisionDeny, Code: wfcore.WF6001,
		Reason: "the operator denied the action"})
}

func denyErr(action wfcore.Action, dec wfcore.Decision) error {
	code := dec.Code
	if code == "" {
		code = wfcore.WF6001
	}
	reason := strings.TrimSpace(dec.Reason)
	if reason == "" {
		reason = "denied by policy"
	}
	return &wfcore.WFError{Code: code, Op: "approval_denied",
		Msg:  fmt.Sprintf("denied %s %s: %s", action.Kind, action.Target, reason),
		Hint: "add the action to [approval.allow] or run with an interactive approver"}
}
