package wfschedule_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfschedule"
)

func newScheduler(t *testing.T, now time.Time) *wfschedule.Scheduler {
	t.Helper()
	s, err := wfschedule.New(wfschedule.Options{
		StatePath: filepath.Join(t.TempDir(), "schedule.json"),
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCronParseAndMinInterval(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 30, 0, 0, time.UTC)
	s := newScheduler(t, now)
	if _, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: 30}, "p",
		wfschedule.Target{Kind: "new"}); wfcore.CodeOf(err) != wfcore.WF5301 {
		t.Fatalf("30s interval = %v, want WF5301", err)
	}
	if _, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingCron, Expr: "*/15 * * * *"}, "p",
		wfschedule.Target{Kind: "new"}); err != nil {
		t.Fatal(err)
	}
	next := wfschedule.Timing{Kind: wfschedule.TimingCron, Expr: "*/15 * * * *"}.Next(now)
	if !next.Equal(time.Date(2026, 12, 21, 10, 45, 0, 0, time.UTC)) {
		t.Fatalf("next = %s", next)
	}
}

func TestDurableAcrossRestart(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "schedule.json")
	s, err := wfschedule.New(wfschedule.Options{StatePath: path, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: 60}, "check",
		wfschedule.Target{Kind: "session", Session: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := wfschedule.New(wfschedule.Options{StatePath: path, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	rules := reopened.List()
	if len(rules) != 1 || rules[0].ID != id || rules[0].Target.Session != "s1" {
		t.Fatalf("rules after restart = %+v", rules)
	}
	due := reopened.Due(now.Add(61 * time.Second))
	if len(due) != 1 || due[0].ID != id {
		t.Fatalf("due = %+v", due)
	}
}

func TestDeliversOnceAndAdvances(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	s := newScheduler(t, now)
	if _, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: 60}, "check",
		wfschedule.Target{Kind: "new"}); err != nil {
		t.Fatal(err)
	}
	var got int
	deliver := func(_ context.Context, r wfschedule.Rule) error {
		got++
		if r.Prompt != "check" {
			t.Fatalf("prompt = %q", r.Prompt)
		}
		return nil
	}
	at := now.Add(61 * time.Second)
	if n, err := s.DeliverDue(context.Background(), at, deliver); err != nil || n != 1 {
		t.Fatalf("first delivery = %d, %v", n, err)
	}
	if n, _ := s.DeliverDue(context.Background(), at, deliver); n != 0 {
		t.Fatalf("second delivery = %d, want 0", n)
	}
	if n, _ := s.DeliverDue(context.Background(), at.Add(60*time.Second), deliver); n != 1 {
		t.Fatalf("next window delivery = %d, want 1", n)
	}
	if got != 2 {
		t.Fatalf("deliveries = %d", got)
	}
}

func TestBlockedRequiresReason(t *testing.T) {
	s := newScheduler(t, time.Now())
	id, err := s.CreateGoal("migrate", 4)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Round(id, wfschedule.Verdict{Kind: "blocked"})
	if wfcore.CodeOf(err) != wfcore.WF5304 {
		t.Fatalf("err = %v, want WF5304", err)
	}
}

func TestVerdictSemantics(t *testing.T) {
	s := newScheduler(t, time.Now())
	id, _ := s.CreateGoal("objective", 8)
	if err := s.Round(id, wfschedule.Verdict{Kind: "continue"}); wfcore.CodeOf(err) != wfcore.WF5301 {
		t.Fatalf("continue without next_steps = %v", err)
	}
	if err := s.Round(id, wfschedule.Verdict{Kind: "complete"}); wfcore.CodeOf(err) != wfcore.WF5301 {
		t.Fatalf("complete without evidence = %v", err)
	}
	if err := s.Round(id, wfschedule.Verdict{Kind: "complete", Evidence: []string{"tests pass"}}); err != nil {
		t.Fatal(err)
	}
	g, _ := s.Goal(id)
	if g.Phase != wfschedule.GoalComplete {
		t.Fatalf("phase = %s", g.Phase)
	}
	if err := s.Round(id, wfschedule.Verdict{Kind: "continue", NextSteps: []string{"more"}}); err == nil {
		t.Fatal("completed goal accepted another round")
	}
}

func TestContinueAtCapBlocksRoundLimit(t *testing.T) {
	s := newScheduler(t, time.Now())
	id, _ := s.CreateGoal("loop", 2)
	for i := 0; i < 2; i++ {
		if err := s.Round(id, wfschedule.Verdict{Kind: "continue", NextSteps: []string{"next"}}); err != nil {
			t.Fatal(err)
		}
	}
	g, _ := s.Goal(id)
	if g.Phase != wfschedule.GoalBlocked || g.BlockedReason == nil || g.BlockedReason.Code != "round-limit" {
		t.Fatalf("goal = %+v", g)
	}
	if g.RoundsStarted != g.MaxGoalRounds {
		t.Fatalf("rounds = %d, max = %d", g.RoundsStarted, g.MaxGoalRounds)
	}
}

func TestInfraPauseDisarmsUntilResume(t *testing.T) {
	s := newScheduler(t, time.Now())
	id, _ := s.CreateGoal("long task", 8)
	if err := s.Pause(id, true); err != nil {
		t.Fatal(err)
	}
	g, _ := s.Goal(id)
	if g.Phase != wfschedule.GoalInfraPaused {
		t.Fatalf("phase = %s", g.Phase)
	}
	if err := s.Round(id, wfschedule.Verdict{Kind: "continue", NextSteps: []string{"x"}}); err == nil {
		t.Fatal("paused goal accepted a round")
	}
	if err := s.Resume(id); err != nil {
		t.Fatal(err)
	}
	if err := s.Round(id, wfschedule.Verdict{Kind: "continue", NextSteps: []string{"x"}}); err != nil {
		t.Fatalf("round after resume: %v", err)
	}
}

func TestIllegalTransitionRejected(t *testing.T) {
	s := newScheduler(t, time.Now())
	id, _ := s.CreateGoal("done goal", 4)
	if err := s.Round(id, wfschedule.Verdict{Kind: "complete", Evidence: []string{"ok"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Resume(id); err == nil {
		t.Fatal("completed goal resumed")
	}
	if err := s.Clear(id); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(id); err == nil {
		t.Fatal("cleared goal cleared twice")
	}
}

// BenchmarkDueAtMax measures a tick with 256 due rules.
func BenchmarkDueAtMax(b *testing.B) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	s, err := wfschedule.New(wfschedule.Options{Now: func() time.Time { return now }})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 256; i++ {
		if _, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: 60}, "p",
			wfschedule.Target{Kind: "new"}); err != nil {
			b.Fatal(err)
		}
	}
	at := now.Add(61 * time.Second)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := len(s.Due(at)); got != 256 {
			b.Fatalf("due = %d", got)
		}
	}
}

func TestRemoveRule(t *testing.T) {
	s, err := wfschedule.New(wfschedule.Options{StatePath: t.TempDir() + "/s.json"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: 60}, "x", wfschedule.Target{Kind: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(id); err != nil {
		t.Fatal(err)
	}
	if got := len(s.List()); got != 0 {
		t.Fatalf("rules after remove = %d", got)
	}
	if err := s.Remove(id); wfcore.CodeOf(err) != wfcore.WF5301 {
		t.Fatalf("second remove error = %v, want WF5301", err)
	}
}
