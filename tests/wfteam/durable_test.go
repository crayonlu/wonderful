package wfteam_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfteam"
	"github.com/crayonlu/wonderful/internal/wftool"
)

func openDurable(t *testing.T) (*wfteam.Durable, *wfdurable.Session) {
	t.Helper()
	mgr, err := wfdurable.OpenManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	s, err := mgr.Open("team-1")
	if err != nil {
		t.Fatal(err)
	}
	d, err := wfteam.LoadDurable(context.Background(), s, wfdurable.RootConversationID,
		wfteam.Options{MaxTasks: 8, Members: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	return d, s
}

// BF-0405-DURABLE: every mutation is a durable entry and replay rebuilds the
// board with the same revisions.
func TestDurableBoardReplays(t *testing.T) {
	d, s := openDurable(t)
	ctx := context.Background()
	task, err := d.Create(ctx, "write docs", "", nil, []string{"docs"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Update(ctx, "root", task.ID, task.Revision, wfteam.Action{Kind: wfteam.Claim})
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.Status != wfteam.InProgress {
		t.Fatalf("task = %+v", res.Task)
	}
	// A fresh replay from the session log sees the same state.
	again, err := wfteam.LoadDurable(ctx, s, wfdurable.RootConversationID,
		wfteam.Options{MaxTasks: 8, Members: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	list := again.Board().List()
	if len(list) != 1 || list[0].Status != wfteam.InProgress || list[0].Revision != 2 {
		t.Fatalf("replayed = %+v", list)
	}
	teamEntries := 0
	for _, e := range s.Entries(wfdurable.RootConversationID) {
		if e.Kind == wfdurable.KindTeam {
			teamEntries++
		}
	}
	if teamEntries < 2 {
		t.Fatalf("team entries = %d, want >=2", teamEntries)
	}
}

// BF-0405-DURABLE: the team_task_* tools mutate the same durable board.
func TestTeamToolsThroughRegistry(t *testing.T) {
	d, s := openDurable(t)
	reg := wftool.New(wftool.Options{})
	if err := wfteam.RegisterToolsForTest(reg, d.Board(), d); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	created, err := reg.ExecuteBatch(ctx, []wfcore.ToolCall{{
		ID: "c1", Name: "team_task_create",
		Args: json.RawMessage(`{"subject":"migrate","write_scopes":["src"]}`),
	}})
	if err != nil || created[0].IsError {
		t.Fatalf("create = %+v, %v", created, err)
	}
	var task wfteam.Task
	if err := json.Unmarshal([]byte(created[0].Content), &task); err != nil {
		t.Fatal(err)
	}
	listed, err := reg.ExecuteBatch(ctx, []wfcore.ToolCall{{ID: "c2", Name: "team_task_list", Args: json.RawMessage(`{}`)}})
	if err != nil || !strings.Contains(listed[0].Content, task.ID) {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	updated, err := reg.ExecuteBatch(ctx, []wfcore.ToolCall{{
		ID: "c3", Name: "team_task_update",
		Args: json.RawMessage(`{"id":"` + task.ID + `","expected_revision":1,"action":"claim"}`),
	}})
	if err != nil || updated[0].IsError || !strings.Contains(updated[0].Content, `"in_progress"`) {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	// Stale revision is rejected through the tool surface.
	stale, err := reg.ExecuteBatch(ctx, []wfcore.ToolCall{{
		ID: "c4", Name: "team_task_update",
		Args: json.RawMessage(`{"id":"` + task.ID + `","expected_revision":1,"action":"complete"}`),
	}})
	if err != nil || !stale[0].IsError || !strings.Contains(stale[0].Content, "WF5502") {
		t.Fatalf("stale = %+v, %v", stale, err)
	}
	teamEntries := 0
	for _, e := range s.Entries(wfdurable.RootConversationID) {
		if e.Kind == wfdurable.KindTeam {
			teamEntries++
		}
	}
	if teamEntries != 2 {
		t.Fatalf("team entries = %d, want 2", teamEntries)
	}
}
