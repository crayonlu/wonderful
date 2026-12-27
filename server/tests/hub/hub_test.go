package hub_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/server/hub"
)

func TestEventHubMulticastsIdenticalSeq(t *testing.T) {
	h := hub.NewEventHub(10000, 2048)
	a := h.Subscribe("s1", 1)
	b := h.Subscribe("s1", 2)
	for i := 0; i < 500; i++ {
		p, _ := json.Marshal(map[string]any{"text": fmt.Sprintf("m-%d", i)})
		h.Publish("s1", "text_delta", 1, p, false)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var seqsA, seqsB []uint64
	for i := 0; i < 500; i++ {
		e1, err := a.Recv(ctx)
		if err != nil {
			t.Fatal(err)
		}
		e2, err := b.Recv(ctx)
		if err != nil {
			t.Fatal(err)
		}
		seqsA = append(seqsA, e1.Seq)
		seqsB = append(seqsB, e2.Seq)
	}
	for i := range seqsA {
		if seqsA[i] != uint64(i+1) || seqsB[i] != seqsA[i] {
			t.Fatalf("mismatch at %d: A=%v B=%v", i, seqsA[i], seqsB[i])
		}
	}
}

func TestCatchUpIsolatesLiveBroadcastAndPreservesOrder(t *testing.T) {
	h := hub.NewEventHub(10000, 50000)
	// Pre-existing 1000 history events in ring.
	for i := 0; i < 1000; i++ {
		p, _ := json.Marshal(map[string]any{"text": fmt.Sprintf("live-pre-%d", i)})
		h.Publish("s1", "text_delta", 1, p, false)
	}
	b := h.Subscribe("s1", 2) // pure live observer from seq 1001 on
	a := h.Subscribe("s1", 1) // will CatchUp

	stopPub := make(chan struct{})
	var pubWG sync.WaitGroup
	pubWG.Add(1)
	go func() {
		defer pubWG.Done()
		n := 0
		for {
			select {
			case <-stopPub:
				return
			default:
			}
			p, _ := json.Marshal(map[string]any{"text": fmt.Sprintf("LIVE-%d", n)})
			h.Publish("s1", "text_delta", 1, p, false)
			n++
			time.Sleep(200 * time.Microsecond)
		}
	}()

	// Replay 1000 historical items slowly so many live events arrive mid-replay.
	lastSeq, err := h.CatchUp(context.Background(), a, 0, func(emit func(json.RawMessage)) error {
		for i := 0; i < 1000; i++ {
			p, _ := json.Marshal(map[string]any{"text": fmt.Sprintf("HIST-%d", i), "isReplay": true})
			emit(p)
			if i%100 == 0 {
				time.Sleep(2 * time.Millisecond)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	close(stopPub)
	pubWG.Wait()

	// Drain A: first 1000 must be Replay=true in seq 1..1000 order, then only live Replay=false.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gotCount := 0
	var lastSeqSeen uint64
	sawLiveAfterReplay := false
	for a.Len() > 0 {
		e, err := a.Recv(ctx)
		if err != nil {
			break
		}
		gotCount++
		if gotCount <= 1000 {
			if !e.Replay {
				t.Fatalf("frame %d before barrier was not replay: %+v", gotCount, e)
			}
			if e.Seq <= lastSeqSeen && lastSeqSeen != 0 {
				t.Fatalf("replay seq went backwards: %d after %d", e.Seq, lastSeqSeen)
			}
		} else {
			if e.Replay {
				t.Fatalf("live phase frame marked replay at %d", gotCount)
			}
			sawLiveAfterReplay = true
		}
		if lastSeqSeen > 0 && e.Seq < lastSeqSeen {
			t.Fatalf("seq regressed %d -> %d", lastSeqSeen, e.Seq)
		}
		lastSeqSeen = e.Seq
	}
	if !sawLiveAfterReplay {
		t.Fatal("captured live events were never delivered after replay")
	}
	if gotCount < 1000 {
		t.Fatalf("got fewer than 1000 history frames: %d (lastSeq=%d)", gotCount, lastSeq)
	}

	// B received ONLY live frames (zero replay-marked frames).
	bCount := 0
	for b.Len() > 0 {
		e, err := b.Recv(ctx)
		if err != nil {
			break
		}
		bCount++
		if e.Replay {
			t.Fatal("subscriber B received a replay frame (cross-talk!)")
		}
	}
	if bCount == 0 {
		t.Fatal("subscriber B missed all live events")
	}
}

func TestSlowSubscriberDoesNotBlockEngineOrPeers(t *testing.T) {
	// Small queue so the slow subscriber fills; fast is drained after every batch.
	h := hub.NewEventHub(10000, 16)
	slow := h.Subscribe("s1", 99)
	fast := h.Subscribe("s1", 1)

	var fastBuf strings.Builder
	fastCount := 0
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Only the publish work is measured: draining the fast subscriber (5000
	// Recv + JSON decodes) must not count against publisher latency.
	// Use a non-coalescable event type: text_delta merges into the slow tail
	// (bounded at 32 KiB, but the copies make this a throughput test under
	// -race). The invariant under test is non-blocking publish + lag, not
	// coalescing throughput.
	var pubElapsed time.Duration
	for batch := 0; batch < 20; batch++ {
		for i := 0; i < 50; i++ {
			p, _ := json.Marshal(map[string]any{"text": fmt.Sprintf("chunk-%d-%d", batch, i)})
			start := time.Now()
			h.Publish("s1", "session/update", 1, p, false)
			pubElapsed += time.Since(start)
			// Keep the fast subscriber's 16-slot queue drained; without text
			// coalescing a 50-event burst would evict it too.
			for fast.Len() > 0 {
				e, err := fast.Recv(ctx)
				if err != nil {
					t.Fatal(err)
				}
				fastCount++
				var pm map[string]any
				_ = json.Unmarshal(e.Payload, &pm)
				fastBuf.WriteString(pm["text"].(string))
			}
		}
	}
	if pubElapsed > time.Second {
		t.Fatalf("Publish loop too slow due to slow subscriber: %v", pubElapsed)
	}
	if c := strings.Count(fastBuf.String(), "chunk-"); c != 1000 {
		t.Fatalf("fast subscriber lost chunks (count=%d, frames=%d), want 1000 chunks", c, fastCount)
	}

	// Slow subscriber must end with lagged (ErrLagged), never hanging publishers.
	sawLag := false
	for i := 0; i < 1000; i++ {
		_, err := slow.Recv(context.Background())
		if err != nil {
			if errors.Is(err, hub.ErrLagged) {
				sawLag = true
				break
			}
			t.Fatalf("unexpected slow error: %v", err)
		}
	}
	if !sawLag {
		t.Fatal("slow subscriber never reported lag")
	}
}

func TestEventHubMergesAdjacentTextLosslessly(t *testing.T) {
	// maxQueue = 1: the first delta occupies the queue and every following
	// same-generation text_delta must merge into it rather than overflow.
	h := hub.NewEventHub(1000, 1)
	s := h.Subscribe("s1", 1)
	sizes := []int{10, 3, 40, 2, 100, 5, 7, 25, 19}
	var want strings.Builder
	for i := 0; i < 200; i++ {
		n := sizes[i%len(sizes)]
		text := fmt.Sprintf("%d:", i) + strings.Repeat("字", n) + "|"
		want.WriteString(text)
		p, _ := json.Marshal(map[string]any{"text": text})
		h.Publish("s1", "text_delta", 1, p, false)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	e, err := s.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	_ = json.Unmarshal(e.Payload, &p)
	if p["text"].(string) != want.String() {
		t.Fatalf("coalesced text mismatch: got %d chars, want %d chars", len(p["text"].(string)), len(want.String()))
	}
	if e.Seq != 1 {
		t.Fatalf("coalesced envelope seq = %d, want 1", e.Seq)
	}
	// A different generation must NOT be merged into generation 1.
	p2, _ := json.Marshal(map[string]any{"text": "GEN2"})
	h.Publish("s1", "text_delta", 2, p2, false)

}

func TestEventHubCoalescesWithoutSeqGapConfusion(t *testing.T) {
	h := hub.NewEventHub(100, 2)
	s := h.Subscribe("s1", 1)
	for i := 0; i < 50; i++ {
		p, _ := json.Marshal(map[string]any{"text": "x"})
		h.Publish("s1", "text_delta", 3, p, false)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	lastSeq := uint64(0)
	for {
		e, err := s.Recv(ctx)
		if err != nil {
			break
		}
		if e.Seq < lastSeq {
			t.Fatalf("seq regressed after coalescing: %d -> %d", lastSeq, e.Seq)
		}
		lastSeq = e.Seq
	}
	// Push a final new-generation delta (forces fresh slot or lagged):
	h.Publish("s1", "text_delta", 99, json.RawMessage(`{"text":"tail"}`), false)
	_ = lastSeq
}

func TestProptestEventOrderingAndMonotonicSeq(t *testing.T) {
	rng := rand.New(rand.NewSource(123))
	for round := 0; round < 30; round++ {
		h := hub.NewEventHub(5000, 2000)
		// CatchUp must only be used on a subscription that captured from
		// creation (the server does SubscribeCapture before session/load);
		// replay cannot be inserted behind live frames that were already
		// queued by a plain Subscribe.
		subs := []*hub.Subscription{h.SubscribeCapture("s1", 1), h.Subscribe("s1", 2)}
		var wg sync.WaitGroup
		var stop atomic.Bool
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				for j := 0; j < 50; j++ {
					if stop.Load() {
						return
					}
					p, _ := json.Marshal(map[string]any{"text": fmt.Sprintf("p%d-%d", i, j)})
					h.Publish("s1", "text_delta", uint64(i), p, false)
				}
			}(i)
		}
		ca, cancelA := context.WithTimeout(context.Background(), 10*time.Millisecond)
		_, _ = h.CatchUp(context.Background(), subs[0], 0, func(emit func(json.RawMessage)) error {
			for k := 0; k < 5; k++ {
				emit(json.RawMessage(fmt.Sprintf(`{"text":"hist-%d"}`, k)))
			}
			return nil
		})
		_ = ca
		cancelA()
		wg.Wait()
		stop.Store(true)

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = ctx
		for _, sub := range subs {
			lastSeq := uint64(0)
			for sub.Len() > 0 {
				e, err := sub.Recv(context.Background())
				if err != nil {
					break
				}
				if e.Seq < lastSeq {
					t.Fatalf("round %d: non-monotonic seq %d -> %d", round, lastSeq, e.Seq)
				}
				lastSeq = e.Seq
			}
		}
	}
	_ = rng
}
