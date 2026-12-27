package interactions_test

import (
	"encoding/json"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/crayonlu/wonderful/server/interactions"
)

func TestFiftyConcurrentResolvesExactlyOnce(t *testing.T) {
	r := interactions.NewRegistry()
	var broadcasts atomic.Int32
	r.OnClose = func(ev interactions.ClosedEvent) { broadcasts.Add(1) }
	r.Open(interactions.Interaction{ID: "i1", SessionID: "s1", Kind: "permission", Payload: json.RawMessage(`{"kind":"fs_write"}`)})

	var cbCalls atomic.Int32
	var lastAnswer atomic.Int32 // -1 init, 0 deny, 1 allow
	lastAnswer.Store(-1)
	var winners atomic.Int32
	var losers atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			allow := i%2 == 0
			res, err := r.Resolve("s1", "i1", func() error {
				cbCalls.Add(1)
				if allow {
					lastAnswer.Store(1)
				} else {
					lastAnswer.Store(0)
				}
				return nil
			})
			if err != nil {
				t.Errorf("resolve error: %v", err)
				return
			}
			if res.Accepted {
				winners.Add(1)
			} else if res.AlreadyClosed {
				losers.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if cbCalls.Load() != 1 || winners.Load() != 1 || losers.Load() != 49 {
		t.Fatalf("callback=%d winners=%d losers=%d, want 1/1/49", cbCalls.Load(), winners.Load(), losers.Load())
	}
	if broadcasts.Load() != 1 {
		t.Fatalf("broadcast count = %d, want 1", broadcasts.Load())
	}
	// OpenForSession must no longer return resolved item.
	if got := r.OpenForSession("s1"); len(got) != 0 {
		t.Fatalf("resolved interaction still open: %v", got)
	}
	_ = lastAnswer.Load()
}

func TestInteractionReplayForLateAttachOnlyOpen(t *testing.T) {
	r := interactions.NewRegistry()
	r.Open(interactions.Interaction{ID: "i1", SessionID: "s1"})
	r.Open(interactions.Interaction{ID: "i2", SessionID: "s1"})
	aOpen := r.OpenForSession("s1")
	if len(aOpen) != 2 {
		t.Fatalf("A got %d open, want 2", len(aOpen))
	}
	res, err := r.Resolve("s1", "i1", func() error { return nil })
	if err != nil || !res.Accepted {
		t.Fatalf("resolve i1 failed: %+v %v", res, err)
	}
	bOpen := r.OpenForSession("s1")
	if len(bOpen) != 1 || bOpen[0].ID != "i2" {
		t.Fatalf("B should see only i2, got %+v", bOpen)
	}
}

func TestInteractionCancelSessionOnlyAffectsTarget(t *testing.T) {
	r := interactions.NewRegistry()
	var closed []interactions.ClosedEvent
	var mu sync.Mutex
	r.OnClose = func(ev interactions.ClosedEvent) {
		mu.Lock()
		closed = append(closed, ev)
		mu.Unlock()
	}
	for _, s := range []string{"s1", "s2"} {
		r.Open(interactions.Interaction{ID: "a", SessionID: s})
		r.Open(interactions.Interaction{ID: "b", SessionID: s})
	}
	cancelled := r.CancelSession("s1")
	if len(cancelled) != 2 {
		t.Fatalf("cancelled %d items, want 2", len(cancelled))
	}
	if got := r.OpenForSession("s1"); len(got) != 0 {
		t.Fatalf("s1 still has open items: %v", got)
	}
	if got := r.OpenForSession("s2"); len(got) != 2 {
		t.Fatalf("s2 affected by s1 cancel: %v", got)
	}
	mu.Lock()
	if len(closed) != 2 {
		t.Fatalf("cancel broadcasts = %d, want 2", len(closed))
	}
	mu.Unlock()
}

func TestInteractionRegistryIdempotentResolve(t *testing.T) {
	r := interactions.NewRegistry()
	r.Open(interactions.Interaction{ID: "x", SessionID: "s1"})
	_, _ = r.Resolve("s1", "x", func() error { return nil })
	res, err := r.Resolve("s1", "x", func() error { t.Error("answer must not run twice"); return nil })
	if err != nil || res.Accepted || !res.AlreadyClosed {
		t.Fatalf("second resolve = %+v, err=%v", res, err)
	}
	// Wrong session pairing is rejected as an error, not accepted.
	if _, err := r.Resolve("other-session", "x", func() error { return nil }); err == nil {
		t.Fatal("cross-session resolve must return error")
	}
}

func TestProptestInteractionLifecycleLinearizable(t *testing.T) {
	for round := 0; round < 20; round++ {
		r := interactions.NewRegistry()
		var cbTotal atomic.Int32
		var broadcastTotal atomic.Int32
		r.OnClose = func(interactions.ClosedEvent) { broadcastTotal.Add(1) }
		for i := 0; i < 20; i++ {
			r.Open(interactions.Interaction{ID: "id-" + itoaSmall(i), SessionID: "s1"})
		}
		var wg sync.WaitGroup
		for g := 0; g < 12; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				local := rand.New(rand.NewSource(int64(g*100 + round)))
				for j := 0; j < 15; j++ {
					id := "id-" + itoaSmall(local.Intn(20))
					_, _ = r.Resolve("s1", id, func() error {
						cbTotal.Add(1)
						return nil
					})
				}
			}(g)
		}
		wg.Wait()
		remaining := r.OpenForSession("s1")
		// Either everything got resolved or CancelSession cleans the rest.
		if len(remaining) > 0 {
			cancelled := r.CancelSession("s1")
			if len(cancelled) != len(remaining) {
				t.Fatalf("cancel mismatch")
			}
		}
		if cbTotal.Load() != broadcastTotal.Load() {
			t.Fatalf("callbacks=%d broadcasts=%d mismatch", cbTotal.Load(), broadcastTotal.Load())
		}
	}
}

func itoaSmall(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}
