package wfcontinue_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontinue"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func TestViewFromDurableSession(t *testing.T) {
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open("sess-1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conv := wfdurable.RootConversationID
	if err := s.SetAgent(ctx, conv, wfdurable.AgentState{Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(ctx, conv, "finish the migration"); err != nil {
		t.Fatal(err)
	}
	planFile := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planFile, []byte("# Plan\n- [x] step one\n- [ ] step two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		if err := tx.PutDocument(conv, "wf.plan", 1, map[string]any{
			"state": "approved", "goal": "migrate auth", "plan_file": planFile,
		}); err != nil {
			return err
		}
		if err := tx.PutDocument(conv, "wf.todo", 1, map[string]any{
			"items": []map[string]any{
				{"id": "t1", "content": "write schema", "status": "done"},
				{"id": "t2", "content": "migrate handlers", "status": "pending"},
			},
		}); err != nil {
			return err
		}
		tx.Append(conv, wfdurable.KindAssistant, 1, []message.Message{
			message.ItemAssistant{Content: []message.AssistantBlock{{Type: "text", Text: "next: add tests"}}},
		}, nil)
		tx.Append(conv, wfdurable.KindToolResult, 1, []message.Message{
			message.ItemToolResult{ID: "c1", IsError: true,
				Content: []message.Content{{Type: "text", Text: "compile failed"}}},
		}, nil)
		tx.Append(conv, wfdurable.KindCompaction, 2, nil, map[string]any{"summary": "handoff: two files left"})
		tx.Append(conv, wfdurable.KindUser, 1, []message.Message{
			message.ItemUser{ID: "runtime-context", Content: []message.Content{
				{Type: "text", Text: "<runtime-context>model: m</runtime-context>"},
			}},
		}, nil)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	v, err := wfcontinue.ViewFromSession(s, conv, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if v.Cwd != dir || v.SessionID != "sess-1" {
		t.Fatalf("view identity = %+v", v)
	}
	if v.Goal == nil || v.Goal.Objective != "migrate auth" {
		t.Fatalf("goal = %+v", v.Goal)
	}
	if v.Plan == nil || !v.Plan.Approved || len(v.Plan.Steps) != 2 || !v.Plan.Steps[0].Done || v.Plan.Steps[1].Done {
		t.Fatalf("plan = %+v", v.Plan)
	}
	if len(v.Todos) != 2 || v.Todos[0].Text != "write schema" || !v.Todos[0].Done || v.Todos[1].Done {
		t.Fatalf("todos = %+v", v.Todos)
	}
	if v.LastUser != "finish the migration" || v.LastAssistant != "next: add tests" {
		t.Fatalf("last messages = %q / %q", v.LastUser, v.LastAssistant)
	}
	if v.LastFailure == nil || v.LastFailure.Message != "compile failed" || !v.LastFailure.Retryable {
		t.Fatalf("failure = %+v", v.LastFailure)
	}
	if v.Handoff == nil || v.Handoff.Summary != "handoff: two files left" {
		t.Fatalf("handoff = %+v", v.Handoff)
	}

	// Resolution uses the goal layer and keeps the pending todos.
	res, err := wfcontinue.Resolve(v, v.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if res.State.Source != wfcontinue.SourceGoal || res.State.Objective != "migrate auth" {
		t.Fatalf("resolution = %+v", res.State)
	}

	before := len(s.Entries(conv))
	if err := wfcontinue.Inject(ctx, s, conv, "Continue."); err != nil {
		t.Fatal(err)
	}
	after := s.Entries(conv)
	if len(after) != before+1 {
		t.Fatalf("inject added %d entries", len(after)-before)
	}
	last := after[len(after)-1]
	if last.Kind != wfdurable.KindUser {
		t.Fatalf("injected kind = %s", last.Kind)
	}
}
