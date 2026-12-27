// Package wfplan implements the todo state machine and the plan Gate (issue 0305).
package wfplan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PlanState is the explicit approval state machine.
type PlanState string

const (
	PlanOff              PlanState = "off"
	PlanPlanning         PlanState = "planning"
	PlanAwaitingApproval PlanState = "awaiting_approval"
	PlanApproved         PlanState = "approved"
	PlanRejected         PlanState = "rejected"
)

// ApprovalSource records who approved.
type ApprovalSource string

const (
	ApproveCLI    ApprovalSource = "cli"
	ApproveConfig ApprovalSource = "config"
	ApproveTTY    ApprovalSource = "tty"
	// ApproveUI is an approval given through a user interface (server/TUI).
	ApproveUI ApprovalSource = "ui"
)

// ReviewDecision is the outcome of a human/UI plan review (issue 0826).
type ReviewDecision struct {
	Decision string // approve | request_changes | quit
	Comment  string
}

// planReviewer is consulted when a plan is submitted without auto-approval.
type planReviewer func(ctx context.Context, planFile, planText string) (ReviewDecision, error)

// Gate is the plan state machine and write guard.
type Gate struct {
	mu        sync.Mutex
	state     PlanState
	goal      string
	planFile  string
	approved  ApprovalSource
	rejectWhy string
	// autoApprove is set by the headless runner when --approve is passed.
	autoApprove bool
	reviewer    planReviewer
}

// SetReviewer installs the review callback consulted by exit_plan_mode when
// the plan is not auto-approved. Nil restores headless behaviour.
func (g *Gate) SetReviewer(fn func(ctx context.Context, planFile, planText string) (ReviewDecision, error)) {
	g.mu.Lock()
	if fn == nil {
		g.reviewer = nil
	} else {
		g.reviewer = fn
	}
	g.mu.Unlock()
}

func (g *Gate) review() planReviewer {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reviewer
}

// SetAutoApprove grants CLI approval for every submit (headless --approve).
func (g *Gate) SetAutoApprove(v bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.autoApprove = v
}

// AutoApprove reports whether a submit should be approved automatically.
func (g *Gate) AutoApprove() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.autoApprove
}

// NewGate starts in Off.
func NewGate(planFile string) *Gate {
	return &Gate{state: PlanOff, planFile: planFile}
}

func (g *Gate) State() PlanState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

func (g *Gate) Goal() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.goal
}

func (g *Gate) PlanFile() string { return g.planFile }

func (g *Gate) transition(from []PlanState, to PlanState) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	ok := false
	for _, s := range from {
		if g.state == s {
			ok = true
			break
		}
	}
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3601, Op: "illegal_plan_transition",
			Msg: "cannot move plan from " + string(g.state) + " to " + string(to)}
	}
	g.state = to
	return nil
}

// Enter: Off -> Planning.
func (g *Gate) Enter(goal string) error {
	if err := g.transition([]PlanState{PlanOff}, PlanPlanning); err != nil {
		return err
	}
	g.mu.Lock()
	g.goal = goal
	g.mu.Unlock()
	return nil
}

// Submit: Planning -> AwaitingApproval.
func (g *Gate) Submit() error {
	return g.transition([]PlanState{PlanPlanning}, PlanAwaitingApproval)
}

// Approve: AwaitingApproval -> Approved.
func (g *Gate) Approve(by ApprovalSource) error {
	if by == "" {
		return &wfcore.WFError{Code: wfcore.WF3604, Op: "approval_required", Msg: "approval source is required"}
	}
	if err := g.transition([]PlanState{PlanAwaitingApproval}, PlanApproved); err != nil {
		return err
	}
	g.mu.Lock()
	g.approved = by
	g.mu.Unlock()
	return nil
}

// Reject: AwaitingApproval -> Rejected.
func (g *Gate) Reject(reason string) error {
	if err := g.transition([]PlanState{PlanAwaitingApproval}, PlanRejected); err != nil {
		return err
	}
	g.mu.Lock()
	g.rejectWhy = reason
	g.mu.Unlock()
	return nil
}

// Revise: Rejected -> Planning.
func (g *Gate) Revise() error { return g.transition([]PlanState{PlanRejected}, PlanPlanning) }

// Exit: any -> Off.
func (g *Gate) Exit() error {
	return g.transition([]PlanState{PlanOff, PlanPlanning, PlanAwaitingApproval, PlanApproved, PlanRejected}, PlanOff)
}

// CheckWrite rejects writes while the plan is not approved.
func (g *Gate) CheckWrite(tool string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch g.state {
	case PlanPlanning, PlanAwaitingApproval, PlanRejected:
		return &wfcore.WFError{Code: wfcore.WF3602, Op: "plan_blocks_write",
			Msg:  "plan mode blocks write tool " + tool + " while state=" + string(g.state),
			Hint: "submit the plan and approve it with --approve or the configured approval"}
	default:
		return nil
	}
}

// CheckTool is the ToolGuardSetter hook: read-only tools pass, writes are
// gated. Writing the plan file itself is the one allowed mutation, because the
// plan artifact is what the gate is waiting for.
func (g *Gate) CheckTool(_ context.Context, call wfcore.ToolCall, tool wfcore.Tool) error {
	if tool != nil && tool.IsReadOnly() {
		return nil
	}
	if call.Name == "write" || call.Name == "edit" {
		var args struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(call.Args, &args); err == nil && args.Path != "" && sameFile(args.Path, g.planFile) {
			return nil
		}
	}
	return g.CheckWrite(call.Name)
}

// sameFile compares two paths after resolving them to absolute, cleaned form.
func sameFile(a, b string) bool {
	abs := func(p string) string {
		if x, err := filepath.Abs(p); err == nil {
			return x
		}
		return filepath.Clean(p)
	}
	return abs(a) == abs(b)
}

// ValidatePlanFile checks plan.md exists and starts with '#'.
func ValidatePlanFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF3603, Op: "plan_invalid", Msg: "cannot read plan file: " + err.Error()}
	}
	if !strings.HasPrefix(strings.TrimSpace(string(b)), "#") {
		return &wfcore.WFError{Code: wfcore.WF3603, Op: "plan_invalid", Msg: "plan.md must start with #"}
	}
	return nil
}
