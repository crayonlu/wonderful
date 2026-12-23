package wfcore

import "context"

// ApprovalPolicy decides whether an action may run (issue 0501). Decide is a
// pure function of its arguments: it assigns no ticket and blocks on nothing.
// The runner turns an Ask into a ticket and waits for the answer out of band.
type ApprovalPolicy interface {
	Plugin
	Decide(action *Action) Decision
	// OnAnswer resolves a pending ticket. It must be safe to call from another
	// goroutine, e.g. a frontend answering over JSON-RPC or stdin.
	OnAnswer(ctx context.Context, ticket uint64, answer Answer) error
}

// ActionKind classifies a tool call for approval purposes.
type ActionKind string

const (
	ActionFsWrite   ActionKind = "fs_write"
	ActionFsEdit    ActionKind = "fs_edit"
	ActionShellRun  ActionKind = "shell_run"
	ActionNetEgress ActionKind = "net_egress"
	ActionMcpCall   ActionKind = "mcp_call"
)

// Action describes what a tool is about to do, before its handle is touched.
type Action struct {
	Kind       ActionKind
	Target     string // normalized path / command / url / server::tool
	ToolName   string
	ToolCallID string
}

// DecisionKind is one of the three verdicts. When it is Ask, Ticket is assigned
// by the runner, not by Decide.
type DecisionKind string

const (
	DecisionAllow DecisionKind = "allow"
	DecisionDeny  DecisionKind = "deny"
	DecisionAsk   DecisionKind = "ask"
)

// Answer is a human's reply to an approval request.
type Answer string

const (
	AnswerYes Answer = "yes"
	AnswerNo  Answer = "no"
)

// Decision is one policy verdict. Code is set for a Deny so the runner can
// distinguish "the operator said no" (WF6001) from "there is no channel"
// (WF6002).
type Decision struct {
	Kind   DecisionKind
	Reason string
	Ticket uint64
	Code   WFCode
}
