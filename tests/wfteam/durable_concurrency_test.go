package wfteam_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfteam"
)

func TestTwoDurableHandlesShareIDsAndCASAcrossDurableLog(t *testing.T) {
	ctx := context.Background()
	mgr, err := wfdurable.OpenManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Close() }()
	sess, err := mgr.Open("team-multi")
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	d1, err := wfteam.LoadDurable(ctx, sess, conv, wfteam.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := wfteam.LoadDurable(ctx, sess, conv, wfteam.Options{})
	if err != nil {
		t.Fatal(err)
	}

	t1, err := d1.Create(ctx, "first", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := d2.Create(ctx, "second", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if t1.ID == t2.ID {
		t.Fatalf("two handles minted duplicate task id %s", t1.ID)
	}

	// Stale CAS from d2 against revision that d1 already bumped must fail.
	if _, err := d1.Update(ctx, "root", t1.ID, 1, wfteam.Action{Kind: wfteam.Edit, Subject: "first edited"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d2.Update(ctx, "root", t1.ID, 1, wfteam.Action{Kind: wfteam.Edit, Subject: "stale edit"}); wfcore.CodeOf(err) != wfcore.WF5502 {
		t.Fatalf("stale cross-handle update err = %v, want WF5502", err)
	}

	// Reload from durable log: no duplicate/overwrite and both tasks present.
	d3, err := wfteam.LoadDurable(ctx, sess, conv, wfteam.Options{})
	if err != nil {
		t.Fatal(err)
	}
	list := d3.Board().List()
	if len(list) != 2 {
		t.Fatalf("reloaded tasks = %d, want 2: %+v", len(list), list)
	}
	subjects := map[string]bool{}
	for _, t := range list {
		subjects[t.Subject] = true
	}
	if !subjects["first edited"] || !subjects["second"] {
		t.Fatalf("reloaded subjects wrong: %+v", list)
	}
}

func TestDurableCommitFailureDoesNotMutateMemoryBoard(t *testing.T) {
	ctx := context.Background()
	mgr, err := wfdurable.OpenManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sess, err := mgr.Open("team-closed")
	if err != nil {
		t.Fatal(err)
	}
	d, err := wfteam.LoadDurable(ctx, sess, wfdurable.RootConversationID, wfteam.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Close manager/session so Commit must fail, then attempt a create.
	_ = mgr.Close()
	if _, err := d.Create(ctx, "should not persist", "", nil, nil); err == nil {
		t.Fatal("expected commit error after session close")
	}
	if got := len(d.Board().List()); got != 0 {
		t.Fatalf("in-memory board gained %d tasks after failed commit", got)
	}
}
