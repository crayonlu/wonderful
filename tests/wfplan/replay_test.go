package wfplan_test

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfplan"
)

func TestReplayRestoresTodoAndPlanState(t *testing.T) {
	dir := t.TempDir()
	planFile := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planFile, []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ops := []wfplan.ReplayOp{
		{Kind: wfplan.OpEnter, Goal: "ship feature"},
		{Kind: wfplan.OpTodo, Todos: []wfplan.TodoItem{
			{ID: "1", Content: "design", Status: wfplan.TodoPending},
			{ID: "2", Content: "build", Status: wfplan.TodoInProgress},
		}},
		{Kind: wfplan.OpSubmit},
		{Kind: wfplan.OpApprove},
		{Kind: wfplan.OpTodo, Merge: true, Todos: []wfplan.TodoItem{
			{ID: "2", Content: "build", Status: wfplan.TodoDone},
			{ID: "3", Content: "test", Status: wfplan.TodoPending},
		}},
	}
	res := wfplan.Replay(planFile, ops)
	if res.State != wfplan.PlanApproved || !res.Approved || res.ApprovalSource != wfplan.ApproveCLI {
		t.Fatalf("res = %+v", res)
	}
	if err := res.CheckInvariant(); err != nil {
		t.Fatalf("invariant: %v", err)
	}
	byID := map[string]wfplan.TodoItem{}
	for _, it := range res.Todos {
		byID[it.ID] = it
	}
	if byID["2"].Status != wfplan.TodoDone || byID["3"].Status != wfplan.TodoPending {
		t.Fatalf("todos = %+v", res.Todos)
	}

	// JSON round-trip: the persisted-log form must replay to the same state.
	raw, err := json.Marshal(ops)
	if err != nil {
		t.Fatal(err)
	}
	res2, err := wfplan.ReplayJSON(planFile, raw)
	if err != nil {
		t.Fatal(err)
	}
	if res2.State != res.State || len(res2.Todos) != len(res.Todos) {
		t.Fatalf("json replay = %+v, want %+v", res2, res)
	}
}

func TestReplayWriteGuardBlocksUnapproved(t *testing.T) {
	ops := []wfplan.ReplayOp{
		{Kind: wfplan.OpEnter, Goal: "g"},
		{Kind: wfplan.OpSubmit},
	}
	res := wfplan.Replay("plan.md", ops)
	if res.State != wfplan.PlanAwaitingApproval {
		t.Fatalf("state = %s, want awaiting_approval", res.State)
	}
	if err := wfplan.ReplayGate("plan.md", ops, "write"); err == nil {
		t.Fatal("unapproved replay must block writes")
	}
}

// proptest: random transcripts must never reach approved without running the
// Enter -> Submit -> Approve chain, and replay must be deterministic.
func TestProptestPlanGateNeverReachesApprovedWithoutSubmitAndApprove(t *testing.T) {
	kinds := []wfplan.ReplayOpKind{
		wfplan.OpEnter, wfplan.OpSubmit, wfplan.OpApprove,
		wfplan.OpReject, wfplan.OpRevise, wfplan.OpExit, wfplan.OpTodo,
	}
	rng := rand.New(rand.NewSource(42))
	for iter := 0; iter < 20000; iter++ {
		n := rng.Intn(12)
		ops := make([]wfplan.ReplayOp, 0, n)
		hadEnter, hadSubmit, hadApprove := false, false, false
		for i := 0; i < n; i++ {
			k := kinds[rng.Intn(len(kinds))]
			switch k {
			case wfplan.OpEnter:
				ops = append(ops, wfplan.ReplayOp{Kind: k, Goal: "g"})
				hadEnter = true
			case wfplan.OpSubmit:
				ops = append(ops, wfplan.ReplayOp{Kind: k})
				hadSubmit = true
			case wfplan.OpApprove:
				ops = append(ops, wfplan.ReplayOp{Kind: k})
				hadApprove = true
			case wfplan.OpTodo:
				ops = append(ops, wfplan.ReplayOp{Kind: k, Todos: []wfplan.TodoItem{
					{ID: "1", Content: "c", Status: wfplan.TodoPending},
				}})
			default:
				ops = append(ops, wfplan.ReplayOp{Kind: k})
			}
		}
		res := wfplan.Replay("plan.md", ops)
		if err := res.CheckInvariant(); err != nil {
			t.Fatalf("iter %d reached approved without approval: %v\nops=%+v", iter, err, ops)
		}
		if res.State == wfplan.PlanApproved && !(hadEnter && hadSubmit && hadApprove) {
			t.Fatalf("iter %d approved with incomplete chain enter=%v submit=%v approve=%v",
				iter, hadEnter, hadSubmit, hadApprove)
		}
		// Determinism: the same transcript replays identically.
		again := wfplan.Replay("plan.md", ops)
		if again.State != res.State || again.ReachedApproved != res.ReachedApproved {
			t.Fatalf("iter %d replay not deterministic", iter)
		}
	}
}
