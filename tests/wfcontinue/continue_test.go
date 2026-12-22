package wfcontinue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontinue"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func baseView() wfcontinue.View {
	return wfcontinue.View{
		SessionID: "s1", Cwd: "/w", GitRoot: "/w",
		UpdatedAt: now.Add(-10 * time.Minute),
		Goal:      &wfcontinue.GoalRef{Objective: "migrate auth", Phase: "active"},
		Todos: []wfcontinue.TodoItem{
			{ID: "t1", Text: "write schema", Done: true},
			{ID: "t2", Text: "migrate handlers", Done: false},
		},
		Plan:          &wfcontinue.PlanState{Approved: true, Steps: []wfcontinue.TodoItem{{Text: "step", Done: false}}},
		LastUser:      "finish the migration",
		LastAssistant: "next I will add tests",
	}
}

// Goal outranks todo, plan, last request, failure, handoff and assistant.
func TestStateAuthorityOrder(t *testing.T) {
	v := baseView()
	v.LastFailure = &wfcontinue.Failure{Message: "test failed", Retryable: true}
	v.Handoff = &wfcontinue.Handoff{Summary: "handoff"}
	cases := []struct {
		name   string
		mutate func(*wfcontinue.View)
		want   wfcontinue.Source
	}{
		{"goal", func(v *wfcontinue.View) {}, wfcontinue.SourceGoal},
		{"todo", func(v *wfcontinue.View) { v.Goal = nil }, wfcontinue.SourceTodo},
		{"plan", func(v *wfcontinue.View) { v.Goal = nil; v.Todos = nil }, wfcontinue.SourcePlan},
		{"request", func(v *wfcontinue.View) { v.Goal = nil; v.Todos = nil; v.Plan = nil }, wfcontinue.SourceRequest},
		{"failure", func(v *wfcontinue.View) {
			v.Goal, v.Todos, v.Plan, v.LastUser = nil, nil, nil, ""
		}, wfcontinue.SourceFailure},
		{"handoff", func(v *wfcontinue.View) {
			v.Goal, v.Todos, v.Plan, v.LastUser, v.LastFailure = nil, nil, nil, "", nil
		}, wfcontinue.SourceHandoff},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vv := v
			tc.mutate(&vv)
			res, err := wfcontinue.Resolve(vv, now)
			if err != nil {
				t.Fatal(err)
			}
			if res.State.Source != tc.want {
				t.Fatalf("source = %s, want %s", res.State.Source, tc.want)
			}
		})
	}
	// Missing every layer degrades to an empty state, no panic.
	if _, err := wfcontinue.Resolve(wfcontinue.View{SessionID: "x"}, now); wfcore.CodeOf(err) != wfcore.WF5401 {
		t.Fatalf("empty view = %v, want WF5401", err)
	}
}

// Scoring is deterministic and the parts carry the fixed weights.
func TestCandidateScoringDeterministic(t *testing.T) {
	v := baseView()
	a, err := wfcontinue.Resolve(v, now)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := wfcontinue.Resolve(v, now)
	if a.Candidates[0].Score != b.Candidates[0].Score {
		t.Fatalf("score changed: %v vs %v", a.Candidates[0].Score, b.Candidates[0].Score)
	}
	c := a.Candidates[0]
	if c.Parts.Objective == 0 || c.Parts.Recency == 0 || c.Parts.Authority == 0 {
		t.Fatalf("parts = %+v", c.Parts)
	}
	if len(c.Reasons) == 0 {
		t.Fatal("no explain reasons")
	}
}

// An assistant claiming done is not completion evidence.
func TestCompleteIgnoresAssistantDone(t *testing.T) {
	v := baseView()
	v.LastAssistant = "done, all finished"
	res, err := wfcontinue.Resolve(v, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Complete {
		t.Fatal("assistant text completed the task")
	}
	v.Todos = []wfcontinue.TodoItem{{Text: "done", Done: true}}
	res, _ = wfcontinue.Resolve(v, now)
	if !res.Complete {
		t.Fatal("all todos done did not complete")
	}
}

func TestAutoStopsOnNoProgress(t *testing.T) {
	out, err := wfcontinue.Auto(context.Background(), wfcontinue.AutoOptions{MaxTurns: 5},
		func(context.Context) (wfcontinue.StepResult, error) {
			return wfcontinue.StepResult{ProgressHash: "same"}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if out.Stop != wfcontinue.StopNoProgress || out.Turns != 2 {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestAutoMaxTurnsCap(t *testing.T) {
	i := 0
	out, _ := wfcontinue.Auto(context.Background(), wfcontinue.AutoOptions{MaxTurns: 3},
		func(context.Context) (wfcontinue.StepResult, error) {
			i++
			return wfcontinue.StepResult{ProgressHash: string(rune('a' + i))}, nil
		})
	if out.Stop != wfcontinue.StopMaxTurns || out.Turns != 3 {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestAutoAskUserStops(t *testing.T) {
	out, _ := wfcontinue.Auto(context.Background(), wfcontinue.AutoOptions{MaxTurns: 5},
		func(context.Context) (wfcontinue.StepResult, error) {
			return wfcontinue.StepResult{AskedUser: true}, nil
		})
	if out.Stop != wfcontinue.StopAskedUser || out.Turns != 1 {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestAutoRepeatedFailureStops(t *testing.T) {
	out, _ := wfcontinue.Auto(context.Background(), wfcontinue.AutoOptions{MaxTurns: 5},
		func(context.Context) (wfcontinue.StepResult, error) {
			return wfcontinue.StepResult{ProgressHash: "h", FailureSig: "compile"}, nil
		})
	if out.Stop != wfcontinue.StopRepeatedFailure {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestDryRunLeavesPrefixStable(t *testing.T) {
	system, tools := []byte("system"), []byte("tools")
	p, err := wfcontinue.DryRun(baseView(), now, system, tools)
	if err != nil {
		t.Fatal(err)
	}
	if p.PrefixBefore != p.PrefixAfter {
		t.Fatalf("prefix changed: %s vs %s", p.PrefixBefore, p.PrefixAfter)
	}
	if p.Message == "" || p.Resolution == nil {
		t.Fatalf("preview = %+v", p)
	}
}

func TestSelectByCwdAndGitRoot(t *testing.T) {
	near := baseView()
	near.SessionID = "near"
	far := baseView()
	far.SessionID, far.Cwd, far.GitRoot = "far", "/other", "/other"
	got, _, err := wfcontinue.Select([]wfcontinue.View{near, far}, "/w", "/w", now,
		wfcontinue.SelectOptions{})
	if err != nil || got.SessionID != "near" {
		t.Fatalf("select = %+v, %v", got, err)
	}

	// A subagent or archived session is never a candidate.
	sub := baseView()
	sub.SessionID, sub.IsSubagent = "sub", true
	if _, _, err := wfcontinue.Select([]wfcontinue.View{sub}, "/w", "/w", now,
		wfcontinue.SelectOptions{}); wfcore.CodeOf(err) != wfcore.WF5401 {
		t.Fatalf("subagent select = %v", err)
	}

	// Two near candidates with a small gap are ambiguous.
	a, b := baseView(), baseView()
	a.SessionID, b.SessionID = "a", "b"
	if _, cands, err := wfcontinue.Select([]wfcontinue.View{a, b}, "/w", "/w", now,
		wfcontinue.SelectOptions{}); wfcore.CodeOf(err) != wfcore.WF5403 {
		t.Fatalf("ambiguous = %v (cands %d)", err, len(cands))
	}
}

func TestBusyAndCorruptSessions(t *testing.T) {
	v := baseView()
	v.Busy = true
	if _, err := wfcontinue.Resolve(v, now); wfcore.CodeOf(err) != wfcore.WF5402 {
		t.Fatalf("busy = %v", err)
	}
	v = baseView()
	v.Corrupt = true
	if _, err := wfcontinue.Resolve(v, now); wfcore.CodeOf(err) != wfcore.WF5405 {
		t.Fatalf("corrupt = %v", err)
	}
}

func TestResumeLastRequestRequiresNoProgress(t *testing.T) {
	body := []byte(`{"model":"m"}`)
	snap := &wfcontinue.RequestSnapshot{Digest: "d1", Body: body, Retryable: true, CommittedProgress: true}
	if _, err := wfcontinue.ResumeLastRequest(snap, func() (string, []byte, error) {
		return "d1", body, nil
	}); wfcore.CodeOf(err) != wfcore.WF5407 {
		t.Fatalf("progress = %v", err)
	}
}

func TestResumeLastRequestRequiresMatchingDigest(t *testing.T) {
	body := []byte(`{"model":"m"}`)
	snap := &wfcontinue.RequestSnapshot{Digest: "d1", Body: body, Retryable: true}
	if _, err := wfcontinue.ResumeLastRequest(snap, func() (string, []byte, error) {
		return "d2", body, nil
	}); wfcore.CodeOf(err) != wfcore.WF5407 {
		t.Fatalf("digest = %v", err)
	}
}

func TestResumeLastRequestRedeliversIdenticalBody(t *testing.T) {
	body := []byte(`{"model":"m","messages":[]}`)
	snap := &wfcontinue.RequestSnapshot{Digest: "d1", Body: body, Retryable: true}
	got, err := wfcontinue.ResumeLastRequest(snap, func() (string, []byte, error) {
		return "d1", append([]byte(nil), body...), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Body) != string(body) {
		t.Fatalf("body changed: %s", got.Body)
	}
}

func TestResumeLastRequestFallsBackOnWF5407(t *testing.T) {
	body := []byte(`{"model":"m"}`)
	notRetry := &wfcontinue.RequestSnapshot{Digest: "d1", Body: body, Retryable: false}
	if _, err := wfcontinue.ResumeLastRequest(notRetry, func() (string, []byte, error) {
		return "d1", body, nil
	}); wfcore.CodeOf(err) != wfcore.WF5407 {
		t.Fatalf("retryable = %v", err)
	}
	if _, err := wfcontinue.ResumeLastRequest(nil, func() (string, []byte, error) {
		return "d1", body, nil
	}); wfcore.CodeOf(err) != wfcore.WF5407 {
		t.Fatalf("nil snapshot = %v", err)
	}
}

func TestSameSessionContinueLocks(t *testing.T) {
	l := wfcontinue.NewLocker()
	if err := l.Begin("s1"); err != nil {
		t.Fatal(err)
	}
	if err := l.Begin("s1"); wfcore.CodeOf(err) != wfcore.WF5404 {
		t.Fatalf("second begin = %v", err)
	}
	l.End("s1")
	if err := l.Begin("s1"); err != nil {
		t.Fatalf("after end: %v", err)
	}
}

// The loop is bounded for any run function, including one that never finishes.
func TestAutoNeverInfinite(t *testing.T) {
	for i := 0; i < 100; i++ {
		out, _ := wfcontinue.Auto(context.Background(), wfcontinue.AutoOptions{MaxTurns: 4},
			func(context.Context) (wfcontinue.StepResult, error) {
				return wfcontinue.StepResult{ProgressHash: string(rune(i))}, nil
			})
		if out.Turns > 4 {
			t.Fatalf("turns = %d", out.Turns)
		}
	}
}

func TestAutoErrorStops(t *testing.T) {
	out, err := wfcontinue.Auto(context.Background(), wfcontinue.AutoOptions{},
		func(context.Context) (wfcontinue.StepResult, error) {
			return wfcontinue.StepResult{}, errors.New("provider down")
		})
	if err == nil || out.Stop != wfcontinue.StopError {
		t.Fatalf("out = %+v, err = %v", out, err)
	}
}

// BenchmarkResolve measures a model-free resolve.
func BenchmarkResolve(b *testing.B) {
	v := baseView()
	for i := 0; i < b.N; i++ {
		if _, err := wfcontinue.Resolve(v, now); err != nil {
			b.Fatal(err)
		}
	}
}
