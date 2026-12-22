package wfteam_test

import (
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfteam"
)

func newBoard() *wfteam.Board {
	return wfteam.New(wfteam.Options{MaxTasks: 4, Members: []string{"root", "a", "b"}})
}

func TestStaleRevisionIsWF5502(t *testing.T) {
	b := newBoard()
	t1, err := b.Create("subject", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Update("root", t1.ID, t1.Revision, wfteam.Action{Kind: wfteam.Claim}); err != nil {
		t.Fatal(err)
	}
	_, err = b.Update("a", t1.ID, t1.Revision, wfteam.Action{Kind: wfteam.Claim})
	if wfcore.CodeOf(err) != wfcore.WF5502 {
		t.Fatalf("err = %v, want WF5502", err)
	}
}

func TestDependencyReadyAndCycle(t *testing.T) {
	b := newBoard()
	a, _ := b.Create("A", "", nil, nil)
	c, _ := b.Create("B", "", []string{a.ID}, nil)
	if _, err := b.Update("root", c.ID, c.Revision, wfteam.Action{Kind: wfteam.Claim}); wfcore.CodeOf(err) != wfcore.WF5504 {
		t.Fatalf("claim blocked = %v, want WF5504", err)
	}
	if _, err := b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.SetDeps, Dependencies: []string{c.ID}}); wfcore.CodeOf(err) != wfcore.WF5504 {
		t.Fatalf("cycle = %v, want WF5504", err)
	}
	a2, _ := b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.Claim})
	a3, _ := b.Update("root", a.ID, a2.Task.Revision, wfteam.Action{Kind: wfteam.Complete})
	_ = a3
	c2, err := b.Update("root", c.ID, c.Revision, wfteam.Action{Kind: wfteam.Claim})
	if err != nil || c2.Task.Status != wfteam.InProgress {
		t.Fatalf("claim after dependency = %+v, %v", c2, err)
	}
}

func TestWriteScopesAdvisoryOnly(t *testing.T) {
	b := newBoard()
	a, _ := b.Create("A", "", nil, []string{"src/api"})
	c, _ := b.Create("B", "", nil, []string{"src/api/v2"})
	if _, err := b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.Claim}); err != nil {
		t.Fatal(err)
	}
	res, err := b.Update("root", c.ID, c.Revision, wfteam.Action{Kind: wfteam.Claim})
	if err != nil {
		t.Fatalf("overlap blocked the claim: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("overlap produced no warning")
	}
}

func TestDurableReplay(t *testing.T) {
	b := newBoard()
	b.SetMode(true)
	a, _ := b.Create("A", "", nil, nil)
	b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.Claim})
	replayed := wfteam.Replay(b.Events(), wfteam.Options{MaxTasks: 4, Members: []string{"a"}})
	if !replayed.Mode() {
		t.Fatal("team mode lost")
	}
	list := replayed.List()
	if len(list) != 1 || list[0].Status != wfteam.InProgress || list[0].Revision != 2 {
		t.Fatalf("replayed = %+v", list)
	}
}

func TestReassignOnlyToMembers(t *testing.T) {
	b := newBoard()
	a, _ := b.Create("A", "", nil, nil)
	if _, err := b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.Reassign, To: "stranger"}); wfcore.CodeOf(err) != wfcore.WF5505 {
		t.Fatalf("stranger = %v, want WF5505", err)
	}
	res, err := b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.Reassign, To: "a"})
	if err != nil || res.Task.Owner != "a" {
		t.Fatalf("reassign = %+v, %v", res, err)
	}
}

func TestConcurrentClaimOneWins(t *testing.T) {
	b := newBoard()
	a, _ := b.Create("A", "", nil, nil)
	var wg sync.WaitGroup
	var wins, stale int
	var mu sync.Mutex
	for _, who := range []string{"a", "b"} {
		who := who
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Update(who, a.ID, a.Revision, wfteam.Action{Kind: wfteam.Claim})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else if wfcore.CodeOf(err) == wfcore.WF5502 {
				stale++
			}
		}()
	}
	wg.Wait()
	if wins != 1 || stale != 1 {
		t.Fatalf("wins=%d stale=%d", wins, stale)
	}
}

func TestDeleteBlockingTaskRejected(t *testing.T) {
	b := newBoard()
	a, _ := b.Create("A", "", nil, nil)
	b.Create("B", "", []string{a.ID}, nil)
	if _, err := b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.Delete}); wfcore.CodeOf(err) != wfcore.WF5504 {
		t.Fatalf("delete = %v, want WF5504", err)
	}
}

func TestTaskLimitAndTombstone(t *testing.T) {
	b := wfteam.New(wfteam.Options{MaxTasks: 2})
	a, _ := b.Create("A", "", nil, nil)
	b.Create("B", "", nil, nil)
	if _, err := b.Create("C", "", nil, nil); wfcore.CodeOf(err) != wfcore.WF5506 {
		t.Fatalf("limit = %v, want WF5506", err)
	}
	if _, err := b.Update("root", a.ID, a.Revision, wfteam.Action{Kind: wfteam.Delete}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Create("C", "", nil, nil); err != nil {
		t.Fatalf("tombstone still counts against the limit: %v", err)
	}
	if got := len(b.List()); got != 2 {
		t.Fatalf("list = %d, want 2 non-deleted", got)
	}
}

func TestRevisionMonotonic(t *testing.T) {
	b := newBoard()
	task, _ := b.Create("A", "", nil, nil)
	rev := task.Revision
	for i := 0; i < 6; i++ {
		act := wfteam.Action{Kind: wfteam.Claim}
		if i%2 == 1 {
			act = wfteam.Action{Kind: wfteam.Release}
		}
		res, err := b.Update("root", task.ID, rev, act)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if res.Task.Revision <= rev {
			t.Fatalf("revision did not increase: %d -> %d", rev, res.Task.Revision)
		}
		rev = res.Task.Revision
	}
}

// BenchmarkListAtMax measures List with 256 live tasks.
func BenchmarkListAtMax(b *testing.B) {
	board := wfteam.New(wfteam.Options{MaxTasks: 256})
	for i := 0; i < 256; i++ {
		if _, err := board.Create("subject", "", nil, []string{"src/a"}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := len(board.List()); got != 256 {
			b.Fatalf("list = %d", got)
		}
	}
}
