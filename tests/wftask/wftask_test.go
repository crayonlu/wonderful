package wftask_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftask"
)

func newSession(t *testing.T) *wfdurable.Session {
	t.Helper()
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTaskLifecycleAndCheckpoint(t *testing.T) {
	s := newSession(t)
	m := wftask.New(s)
	conv := wfdurable.RootConversationID
	id, err := m.Create(conv, "", conv, wftask.KindGeneration, "request")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Update(id, "stream", []byte(`{"partial":"hel"}`)); err != nil {
		t.Fatal(err)
	}
	task, ok := m.Task(id)
	if !ok || task.Phase != "stream" || string(task.Checkpoint) != `{"partial":"hel"}` {
		t.Fatalf("task = %+v ok=%v", task, ok)
	}
	if err := m.Complete(id); err != nil {
		t.Fatal(err)
	}
	if task, _ := m.Task(id); task.Status != wftask.StatusDone {
		t.Fatalf("status = %s", task.Status)
	}
}

func TestAbortCascadesOwnerTasks(t *testing.T) {
	s := newSession(t)
	m := wftask.New(s)
	conv := wfdurable.RootConversationID
	parent, _ := m.Create(conv, "", conv, wftask.KindSubagent, "spawn")
	child, _ := m.Create(conv, parent, conv, wftask.KindTool, "call")
	other, _ := m.Create(conv, "", conv+1, wftask.KindTool, "call")
	if err := m.Abort(conv); err != nil {
		t.Fatal(err)
	}
	tasks := m.Tasks()
	if tasks[parent].Status != wftask.StatusAborted || tasks[child].Status != wftask.StatusAborted {
		t.Fatalf("cascade: parent=%s child=%s", tasks[parent].Status, tasks[child].Status)
	}
	if tasks[other].Status == wftask.StatusAborted {
		t.Fatalf("unrelated task aborted: %s", tasks[other].Status)
	}
}

func TestLiveStateDeferredAndPersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	m := wftask.New(s)
	conv := wfdurable.RootConversationID
	if err := m.SetLive(context.Background(), conv, wftask.LiveState{
		Run:        &wftask.RunState{TaskID: "r1", Turns: 2},
		Generation: &wftask.GenerationState{Partial: "hel", Model: "m1"},
		Tools:      map[string]*wftask.ToolSlot{"c1": {ID: "c1", Status: "running"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := m.Live(conv); got.Run == nil || got.Run.TaskID != "r1" || got.Generation.Partial != "hel" {
		t.Fatalf("live = %+v", got)
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	s2, err := wfdurable.Open(st2)
	if err != nil {
		t.Fatal(err)
	}
	if got := wftask.New(s2).Live(conv); got.Run == nil || got.Run.TaskID != "r1" {
		t.Fatalf("live after reopen = %+v", got)
	}
}
