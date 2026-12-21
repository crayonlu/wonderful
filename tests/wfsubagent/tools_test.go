package wfsubagent_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
	"github.com/crayonlu/wonderful/internal/wftask"
)

func TestSubagentToolsSurface(t *testing.T) {
	rt := wfsubagent.New(wfsubagent.Options{Runner: wfsubagent.FuncRunner(func(context.Context, wfsubagent.SpawnReq) (wfsubagent.Result, error) {
		return wfsubagent.Result{Output: "done"}, nil
	})})
	tools := wfsubagent.NewTools(rt)
	spawn := tools["spawn_task"]
	res, err := spawn.Invoke(context.Background(), json.RawMessage(`{"prompt":"x","kind":"explore"}`))
	if err != nil || res.IsError {
		t.Fatalf("spawn: %v %v", res, err)
	}
	var out struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(res.Content), &out)
	if out.ID == "" {
		t.Fatal("no id")
	}
	wait, err := tools["wait_task"].Invoke(context.Background(), json.RawMessage(`{"ids":["`+out.ID+`"]}`))
	if err != nil || wait.IsError {
		t.Fatalf("wait: %v %v", wait, err)
	}
	if !json.Valid([]byte(wait.Content)) {
		t.Fatalf("wait content = %s", wait.Content)
	}
	list, err := tools["list_tasks"].Invoke(context.Background(), json.RawMessage(`{}`))
	if err != nil || list.IsError {
		t.Fatalf("list: %v %v", list, err)
	}
	if len(rt.List()) != 1 {
		t.Fatalf("list = %v", rt.List())
	}
	if r, err := tools["send_task"].Invoke(context.Background(), json.RawMessage(`{"id":"`+out.ID+`","message":"hi"}`)); err != nil || r.IsError {
		t.Fatalf("send: %v %v", r, err)
	}
}

func TestSubagentTaskRecordsAndDepth(t *testing.T) {
	s, _ := wfdurable.Open(wfdurable.NewMemory())
	m := wftask.New(s)
	rt := wfsubagent.New(wfsubagent.Options{Tasks: m, MaxDepth: 0, Runner: wfsubagent.FuncRunner(func(context.Context, wfsubagent.SpawnReq) (wfsubagent.Result, error) {
		return wfsubagent.Result{Output: "ok"}, nil
	})})
	id, err := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Wait(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	tasks := m.Tasks()
	found := false
	for _, task := range tasks {
		if task.Kind == wftask.KindSubagent && task.Status == wftask.StatusDone {
			found = true
		}
	}
	if !found {
		t.Fatalf("no completed subagent task: %+v", tasks)
	}
	if _, err := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Prompt: "y", Depth: 1}); wfcore.CodeOf(err) != wfcore.WF5105 {
		t.Fatalf("depth err = %v", err)
	}
}
