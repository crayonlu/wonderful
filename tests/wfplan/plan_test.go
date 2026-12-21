package wfplan_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfplan"
)

type fakeTool struct{ readOnly bool }

func (fakeTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (fakeTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (fakeTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (t fakeTool) IsReadOnly() bool                        { return t.readOnly }
func (t fakeTool) RequiresUserInteraction() bool           { return false }
func (fakeTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{}, nil
}

func TestPlanStateMachineTransitions(t *testing.T) {
	g := wfplan.NewGate(filepath.Join(t.TempDir(), "plan.md"))
	if g.CheckWrite("write") != nil {
		t.Fatal("off should allow writes")
	}
	if err := g.Submit(); wfcore.CodeOf(err) != wfcore.WF3601 {
		t.Fatalf("off->awaiting = %v", err)
	}
	if err := g.Enter("goal"); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckWrite("write"); wfcore.CodeOf(err) != wfcore.WF3602 {
		t.Fatalf("planning write = %v", err)
	}
	if err := g.CheckTool(context.Background(), wfcore.ToolCall{Name: "read"}, fakeTool{readOnly: true}); err != nil {
		t.Fatalf("read-only tool should pass: %v", err)
	}
	if err := g.CheckTool(context.Background(), wfcore.ToolCall{Name: "write"}, fakeTool{}); wfcore.CodeOf(err) != wfcore.WF3602 {
		t.Fatalf("write tool should be blocked: %v", err)
	}
	if err := g.Submit(); err != nil {
		t.Fatal(err)
	}
	if err := g.Approve("cli"); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckWrite("write"); err != nil {
		t.Fatalf("approved should allow: %v", err)
	}
	if err := g.Exit(); err != nil || g.State() != wfplan.PlanOff {
		t.Fatalf("exit: %v state=%s", err, g.State())
	}
}

func TestPlanRejectRevise(t *testing.T) {
	g := wfplan.NewGate("plan.md")
	_ = g.Enter("goal")
	_ = g.Submit()
	if err := g.Reject("no"); err != nil {
		t.Fatal(err)
	}
	if wfcore.CodeOf(g.CheckWrite("edit")) != wfcore.WF3602 {
		t.Fatal("rejected must still block writes")
	}
	if err := g.Revise(); err != nil {
		t.Fatal(err)
	}
	_ = g.Submit()
	if err := g.Approve(""); wfcore.CodeOf(err) != wfcore.WF3604 {
		t.Fatalf("empty approval source = %v", err)
	}
}

func TestTodoMergeReplaceDuplicateAndWarning(t *testing.T) {
	s := wfplan.NewTodoService()
	items, warn, err := s.Write([]wfplan.TodoItem{
		{ID: "1", Content: "a", Status: wfplan.TodoPending},
		{ID: "2", Content: "b", Status: wfplan.TodoInProgress},
	}, false)
	if err != nil || warn != "" || len(items) != 2 {
		t.Fatalf("initial: %v %q %v", items, warn, err)
	}
	items, _, err = s.Write([]wfplan.TodoItem{{ID: "2", Content: "b2", Status: wfplan.TodoDone}}, true)
	if err != nil || len(items) != 2 || items[1].Content != "b2" || items[1].Status != wfplan.TodoDone {
		t.Fatalf("merge: %+v %v", items, err)
	}
	if _, _, err := s.Write([]wfplan.TodoItem{{ID: "1", Content: "x", Status: wfplan.TodoPending}, {ID: "1", Content: "y", Status: wfplan.TodoPending}}, false); wfcore.CodeOf(err) != wfcore.WF3501 {
		t.Fatalf("duplicate = %v", err)
	}
	if _, _, err := s.Write([]wfplan.TodoItem{{ID: "3", Content: "", Status: wfplan.TodoPending}}, false); wfcore.CodeOf(err) != wfcore.WF3502 {
		t.Fatalf("empty = %v", err)
	}
	_, warn, err = s.Write([]wfplan.TodoItem{
		{ID: "a", Content: "a", Status: wfplan.TodoInProgress},
		{ID: "b", Content: "b", Status: wfplan.TodoInProgress},
	}, false)
	if err != nil || warn == "" {
		t.Fatalf("warning = %q err=%v", warn, err)
	}
}

func TestPlanFileValidationAndExitTool(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(path, []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := wfplan.ValidatePlanFile(path); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(path, []byte("not a plan"), 0o644)
	if wfcore.CodeOf(wfplan.ValidatePlanFile(path)) != wfcore.WF3603 {
		t.Fatal("invalid plan should be WF3603")
	}
	_ = os.WriteFile(path, []byte("# Plan\n"), 0o644)
	g := wfplan.NewGate(path)
	_ = g.Enter("goal")
	tools := &wfplan.PlanTools{Gate: g, PlanFile: path, Todo: wfplan.NewTodoService()}
	out, err := (wfplan.ExitPlanModeTool{P: tools}).Invoke(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	// Without an approval source the submit is a typed stop, not a silent pass.
	if !out.IsError || !strings.Contains(out.Content, string(wfcore.WF3604)) {
		t.Fatalf("unapproved submit = %+v", out)
	}
	if out.StopTurn != wfcore.ExitPlanAwaitingApproval {
		t.Fatalf("stop turn = %q", out.StopTurn)
	}
	if g.State() != wfplan.PlanAwaitingApproval {
		t.Fatalf("state = %s", g.State())
	}

	// With --approve the gate opens and the tool reports success.
	g2 := wfplan.NewGate(path)
	g2.SetAutoApprove(true)
	_ = g2.Enter("goal")
	tools2 := &wfplan.PlanTools{Gate: g2, PlanFile: path, Todo: wfplan.NewTodoService()}
	out2, err := (wfplan.ExitPlanModeTool{P: tools2}).Invoke(context.Background(), []byte(`{}`))
	if err != nil || out2.IsError {
		t.Fatalf("approved submit: %v %+v", err, out2)
	}
	if g2.State() != wfplan.PlanApproved {
		t.Fatalf("state = %s, want approved", g2.State())
	}
	if out2.StopTurn != "" {
		t.Fatalf("approved submit must not stop: %q", out2.StopTurn)
	}
}
