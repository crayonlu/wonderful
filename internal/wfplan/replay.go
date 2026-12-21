package wfplan

import (
	"encoding/json"
	"errors"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// ReplayOpKind names one recorded plan/todo mutation in a transcript.
type ReplayOpKind string

const (
	OpEnter   ReplayOpKind = "enter"   // enter_plan_mode (Off -> Planning)
	OpSubmit  ReplayOpKind = "submit"  // exit_plan_mode (Planning -> AwaitingApproval)
	OpApprove ReplayOpKind = "approve" // AwaitingApproval -> Approved
	OpReject  ReplayOpKind = "reject"  // AwaitingApproval -> Rejected
	OpRevise  ReplayOpKind = "revise"  // Rejected -> Planning
	OpExit    ReplayOpKind = "exit"    // any -> Off
	OpTodo    ReplayOpKind = "todo"    // todo write (replace or merge)
)

// ReplayOp is one step of a plan/todo transcript.
type ReplayOp struct {
	Kind   ReplayOpKind `json:"kind"`
	Goal   string       `json:"goal,omitempty"`
	Reason string       `json:"reason,omitempty"`
	Merge  bool         `json:"merge,omitempty"`
	Todos  []TodoItem   `json:"todos,omitempty"`
}

// ReplayResult is the restored terminal state after replaying a transcript.
type ReplayResult struct {
	State           PlanState
	Approved        bool
	ApprovalSource  ApprovalSource
	Todos           []TodoItem
	ReachedApproved bool
	IllegalOps      int
}

// Replay restores todo and plan state from a transcript by applying every op in
// order to a fresh Gate and TodoService. Illegal transitions are recorded but
// never mutate state, so a replayed transcript cannot "skip approval straight to
// approved": Approved is only reachable through Enter -> Submit -> Approve.
func Replay(planFile string, ops []ReplayOp) ReplayResult {
	gate := NewGate(planFile)
	todo := NewTodoService()
	res := ReplayResult{State: gate.State()}
	for i := range ops {
		applyOp(gate, todo, ops[i], &res)
	}
	res.State = gate.State()
	res.Approved = gate.state == PlanApproved
	res.ApprovalSource = gate.approved
	res.Todos = todo.Items()
	return res
}

func applyOp(g *Gate, todo *TodoService, op ReplayOp, res *ReplayResult) {
	switch op.Kind {
	case OpEnter:
		if err := g.Enter(op.Goal); err != nil {
			res.IllegalOps++
		}
	case OpSubmit:
		if err := g.Submit(); err != nil {
			res.IllegalOps++
		}
	case OpApprove:
		if err := g.Approve(ApproveCLI); err != nil {
			res.IllegalOps++
		} else if !res.ReachedApproved {
			res.ReachedApproved = true
		}
	case OpReject:
		if err := g.Reject(op.Reason); err != nil {
			res.IllegalOps++
		}
	case OpRevise:
		if err := g.Revise(); err != nil {
			res.IllegalOps++
		}
	case OpExit:
		if err := g.Exit(); err != nil {
			res.IllegalOps++
		}
	case OpTodo:
		if _, _, err := todo.Write(op.Todos, op.Merge); err != nil {
			res.IllegalOps++
		}
	}
}

// ReplayJSON round-trips a transcript through JSON, the shape a persisted
// session log uses, so replay proves the recorded form — not just in-memory
// state — reconstructs the machine.
func ReplayJSON(planFile string, raw []byte) (ReplayResult, error) {
	var ops []ReplayOp
	if err := json.Unmarshal(raw, &ops); err != nil {
		return ReplayResult{}, &wfcore.WFError{Code: wfcore.WF3001, Op: "replay_parse", Msg: err.Error()}
	}
	return Replay(planFile, ops), nil
}

// ErrNotReplayable guards the invariant test: a transcript that never ran the
// Enter->Submit->Approve chain must not end approved.
var ErrNotReplayable = errors.New("plan gate reached approved without approval")

// CheckInvariant fails if res ended approved without recording an approve op.
func (r ReplayResult) CheckInvariant() error {
	if r.State == PlanApproved && !r.ReachedApproved {
		return ErrNotReplayable
	}
	return nil
}

// ReplayGate replays a transcript and applies the write guard between plan
// phases, proving an approved-only path for writes after replay.
func ReplayGate(planFile string, ops []ReplayOp, tool string) error {
	g := NewGate(planFile)
	todo := NewTodoService()
	var res ReplayResult
	for i := range ops {
		applyOp(g, todo, ops[i], &res)
	}
	if err := g.CheckWrite(tool); err != nil {
		return err
	}
	return nil
}
