package wfcontext_test

import (
	"context"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontext"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Compaction is exactly when the model loses track of work that is still in
// flight. The post-compaction view must remind it, or it duplicates a job and
// never polls a subagent (grok-build re-injects the same three sections).
func TestRuntimeStateIncludesLiveWork(t *testing.T) {
	c := wfcontext.New(testConfig(), wfcontext.Estimator{}, &fakeSum{})
	c.SetRuntimeState(func() wfcore.RuntimeState {
		return wfcore.RuntimeState{
			Jobs:      []string{"j1: go test ./..."},
			Todos:     []string{"[in_progress] wire runtime state"},
			Subagents: []string{"s1 (explore)"},
		}
	})
	out, err := c.Compact(context.Background(), history(6, 260))
	if err != nil {
		t.Fatal(err)
	}
	if out == nil || out.Event == nil {
		t.Fatalf("no compaction: %+v", out)
	}
	rs := out.Event.RuntimeState
	for _, want := range []string{
		"background_jobs_running:",
		"j1: go test ./...",
		"subagents_running:",
		"s1 (explore)",
		"todos_open:",
		"[in_progress] wire runtime state",
	} {
		if !strings.Contains(rs, want) {
			t.Fatalf("runtime state missing %q:\n%s", want, rs)
		}
	}
}

// With nothing in flight the block stays as small as before: no empty headers.
func TestRuntimeStateOmitsEmptySections(t *testing.T) {
	c := wfcontext.New(testConfig(), wfcontext.Estimator{}, &fakeSum{})
	c.SetRuntimeState(func() wfcore.RuntimeState { return wfcore.RuntimeState{} })
	out, err := c.Compact(context.Background(), history(6, 260))
	if err != nil || out == nil || out.Event == nil {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	for _, unwanted := range []string{"background_jobs_running", "subagents_running", "todos_open"} {
		if strings.Contains(out.Event.RuntimeState, unwanted) {
			t.Fatalf("empty section %q was rendered:\n%s", unwanted, out.Event.RuntimeState)
		}
	}
}

// wfcore.RuntimeStateCompactor is the seam the host wires; the concrete
// compactor must satisfy it, or wfrun's wiring silently does nothing.
func TestCompactorImplementsRuntimeStateSeam(t *testing.T) {
	var c any = wfcontext.New(testConfig(), wfcontext.Estimator{}, &fakeSum{})
	if _, ok := c.(wfcore.RuntimeStateCompactor); !ok {
		t.Fatal("*wfcontext.Compactor does not implement wfcore.RuntimeStateCompactor")
	}
}
