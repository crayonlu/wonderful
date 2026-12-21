package wfplan_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfplan"
)

func TestDurableGatePersistsTransitions(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	dg, err := wfplan.NewDurableGate(s, conv, "plan.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := dg.Enter("goal"); err != nil {
		t.Fatal(err)
	}
	if err := dg.Submit(); err != nil {
		t.Fatal(err)
	}
	if err := dg.Approve(wfplan.ApproveCLI); err != nil {
		t.Fatal(err)
	}
	g2, err := wfplan.LoadPlan(s, conv)
	if err != nil {
		t.Fatal(err)
	}
	if g2.State() != wfplan.PlanApproved || g2.Goal() != "goal" || g2.PlanFile() != "plan.md" {
		t.Fatalf("reloaded gate = %s %q %q", g2.State(), g2.Goal(), g2.PlanFile())
	}
}

func TestDurableTodosPersist(t *testing.T) {
	s, _ := wfdurable.Open(wfdurable.NewMemory())
	conv := wfdurable.RootConversationID
	dt := wfplan.NewDurableTodos(s, conv)
	items, _, err := dt.Write(context.Background(), []wfplan.TodoItem{{ID: "1", Content: "a", Status: wfplan.TodoPending}}, false)
	if err != nil || len(items) != 1 {
		t.Fatalf("write: %v %v", items, err)
	}
	if _, _, err := dt.Write(context.Background(), []wfplan.TodoItem{{ID: "1", Content: "a", Status: wfplan.TodoDone}}, true); err != nil {
		t.Fatal(err)
	}
	again := wfplan.LoadTodos(s, conv)
	got := again.Items()
	if len(got) != 1 || got[0].Status != wfplan.TodoDone {
		t.Fatalf("reloaded todos = %+v", got)
	}
}
