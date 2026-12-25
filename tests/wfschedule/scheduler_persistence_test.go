package wfschedule_test

import (
	"context"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfschedule"
)

// An expired rule removed during Due() must stay removed after reopening the
// scheduler from its on-disk state file.
func TestExpiredRemovalPersistedAcrossReopen(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	path := t.TempDir() + "/sched.json"
	s, err := wfschedule.New(wfschedule.Options{StatePath: path, DefaultTTLDays: 7, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: 60}, "ping", wfschedule.Target{Kind: "new"}); err != nil {
		t.Fatal(err)
	}
	// Read at a time past TTL so Due removes it, then reopen from disk.
	pastExpiry := now.Add(8 * 24 * time.Hour)
	_ = s.Due(pastExpiry)
	reopened, err := wfschedule.New(wfschedule.Options{StatePath: path})
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.List(); len(got) != 0 {
		t.Fatalf("expired rule resurrected after reopen: %+v", got)
	}
}

// A fixed 60s interval ticked 20s late must still land on the :00 boundary,
// not drift to :20.
func TestEveryIntervalDoesNotDriftOnLateTicks(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	path := t.TempDir() + "/sched.json"
	s, err := wfschedule.New(wfschedule.Options{StatePath: path, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Schedule(wfschedule.Timing{Kind: wfschedule.TimingEvery, EverySec: 60}, "tick", wfschedule.Target{Kind: "new"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.DeliverDue(context.Background(), now.Add(80*time.Second), func(context.Context, wfschedule.Rule) error { return nil })
	if err != nil || n != 1 {
		t.Fatalf("delivered n=%d err=%v", n, err)
	}
	wantNext := now.Add(120 * time.Second).Unix()
	for _, r := range s.List() {
		if r.ID == id && r.NextAt != wantNext {
			t.Fatalf("NextAt = %d, want %d (drift occurred)", r.NextAt, wantNext)
		}
	}
}
