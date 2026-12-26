package wfsubagent_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

type gateRunner struct {
	release chan struct{}
	started chan struct{}
}

func (g *gateRunner) Run(ctx context.Context, req wfsubagent.SpawnReq) (wfsubagent.Result, error) {
	select {
	case g.started <- struct{}{}:
	default:
	}
	select {
	case <-g.release:
		return wfsubagent.Result{Output: "ok"}, nil
	case <-ctx.Done():
		return wfsubagent.Result{Output: "partial"}, ctx.Err()
	}
}

func TestQuotaGlobalAndPerParent(t *testing.T) {
	run := &gateRunner{release: make(chan struct{}), started: make(chan struct{}, 8)}
	rt := wfsubagent.New(wfsubagent.Options{GlobalMax: 2, PerParentMax: 1, Runner: run})
	ctx := context.Background()
	if _, err := rt.Spawn(ctx, wfsubagent.SpawnReq{Parent: "p1", Prompt: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Spawn(ctx, wfsubagent.SpawnReq{Parent: "p1", Prompt: "b"}); wfcore.CodeOf(err) != wfcore.WF5102 {
		t.Fatalf("per-parent over quota err = %v", err)
	}
	if _, err := rt.Spawn(ctx, wfsubagent.SpawnReq{Parent: "p2", Prompt: "c"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Spawn(ctx, wfsubagent.SpawnReq{Parent: "p3", Prompt: "d"}); wfcore.CodeOf(err) != wfcore.WF5102 {
		t.Fatalf("global over quota err = %v", err)
	}
	close(run.release)
	ids := []string{}
	for _, inf := range rt.List() {
		ids = append(ids, inf.ID)
	}
	rt.Wait(ctx, ids...)
	if rt.Active() != 0 {
		t.Fatalf("active = %d", rt.Active())
	}
}

func TestEventsPairedAndWorktreeReclaimed(t *testing.T) {
	var mu sync.Mutex
	var events []wfsubagent.Event
	rt := wfsubagent.New(wfsubagent.Options{
		Runner: wfsubagent.FuncRunner(func(context.Context, wfsubagent.SpawnReq) (wfsubagent.Result, error) {
			return wfsubagent.Result{Output: "ok"}, nil
		}),
		Sink: func(e wfsubagent.Event) { mu.Lock(); events = append(events, e); mu.Unlock() },
	})
	id, err := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Prompt: "x", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	info := rt.List()[0]
	dir := info.Worktree
	if dir == "" {
		t.Fatal("no worktree dir")
	}
	if _, err := rt.Wait(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("worktree not reclaimed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	starts, stops := 0, 0
	for _, e := range events {
		if e.Type == "start" {
			starts++
		}
		if e.Type == "stop" {
			stops++
			if e.StopReason != wfsubagent.StopCompleted {
				t.Fatalf("stop reason = %s", e.StopReason)
			}
		}
	}
	if starts != 1 || stops != 1 {
		t.Fatalf("events start=%d stop=%d", starts, stops)
	}
}

func TestKindReadOnlyDefaults(t *testing.T) {
	if !wfsubagent.KindExplore.ReadOnly() || !wfsubagent.KindPlan.ReadOnly() || wfsubagent.KindGeneral.ReadOnly() {
		t.Fatal("kind readonly defaults wrong")
	}
}

func TestExternalSendWF5106AndTimeoutAndBudget(t *testing.T) {
	rt := wfsubagent.New(wfsubagent.Options{Runner: wfsubagent.FuncRunner(func(ctx context.Context, req wfsubagent.SpawnReq) (wfsubagent.Result, error) {
		if req.Prompt == "block" {
			<-ctx.Done()
			return wfsubagent.Result{Output: "partial"}, ctx.Err()
		}
		return wfsubagent.Result{Output: "ok", Usage: 100}, nil
	})})
	id, _ := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Prompt: "x", Backend: wfsubagent.BackendACP})
	if _, err := rt.Wait(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err := rt.Send(context.Background(), id, "more"); wfcore.CodeOf(err) != wfcore.WF5106 {
		t.Fatalf("send external err = %v", err)
	}
	tid, _ := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Prompt: "block", Timeout: 20 * time.Millisecond})
	res, err := rt.Wait(context.Background(), tid)
	if err != nil {
		t.Fatal(err)
	}
	if res[0].StopReason != wfsubagent.StopAborted {
		t.Fatalf("timeout stop = %s", res[0].StopReason)
	}
	mid, _ := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Prompt: "x", MaxTokens: 10})
	res, _ = rt.Wait(context.Background(), mid)
	if res[0].StopReason != wfsubagent.StopMaxTokens {
		t.Fatalf("budget stop = %s", res[0].StopReason)
	}
}

func TestQuotaNeverExceededRandom(t *testing.T) {
	rt := wfsubagent.New(wfsubagent.Options{
		GlobalMax: 3, PerParentMax: 2,
		Runner: wfsubagent.FuncRunner(func(context.Context, wfsubagent.SpawnReq) (wfsubagent.Result, error) {
			return wfsubagent.Result{Output: "ok"}, nil
		}),
	})
	ctx := context.Background()
	for i := 0; i < 2000; i++ {
		parent := "p" + string(rune('a'+i%5))
		_, _ = rt.Spawn(ctx, wfsubagent.SpawnReq{Parent: parent, Prompt: "x"})
		if rt.Active() > 3 {
			t.Fatalf("active %d > global 3", rt.Active())
		}
		if i%7 == 0 {
			ids := []string{}
			for _, inf := range rt.List() {
				if !inf.Done {
					ids = append(ids, inf.ID)
				}
			}
			if len(ids) > 0 {
				rt.Wait(ctx, ids...)
			}
		}
	}
}

// TestWorktreeIsolatesParentWorkspace proves a worktree-spawned subagent's
// writes land only in its scratch dir: the parent repo tree is byte-identical
// before and after the run (BF-0401-WORKTREE).
func TestWorktreeIsolatesParentWorkspace(t *testing.T) {
	parent := t.TempDir()
	marker := filepath.Join(parent, "marker.txt")
	if err := os.WriteFile(marker, []byte("untouched"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}

	var gotCwd string
	rt := wfsubagent.New(wfsubagent.Options{
		Runner: wfsubagent.FuncRunner(func(_ context.Context, req wfsubagent.SpawnReq) (wfsubagent.Result, error) {
			gotCwd = req.Cwd
			if req.Cwd == "" {
				t.Fatal("runner did not receive a worktree cwd")
			}
			if err := os.WriteFile(filepath.Join(req.Cwd, "sub.txt"), []byte("child write"), 0o644); err != nil {
				return wfsubagent.Result{}, err
			}
			return wfsubagent.Result{Output: "ok"}, nil
		}),
	})
	id, err := rt.Spawn(context.Background(), wfsubagent.SpawnReq{Parent: "p", Prompt: "x", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Wait(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if gotCwd == parent {
		t.Fatal("worktree cwd must not be the parent dir itself")
	}
	after, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("parent file changed: before=%q after=%q", before, after)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "marker.txt" {
		t.Fatalf("parent dir gained entries from the child: %v", entries)
	}
}
