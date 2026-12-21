package wfdurable_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// blockStore blocks the first CommitBatch so a second admission can run while
// the first batch is in storage.
type blockStore struct {
	*wfdurable.MemoryStorage
	enter   chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockStore) CommitBatch(cs []*wfdurable.Commit) error {
	b.once.Do(func() { close(b.enter) })
	<-b.release
	return b.MemoryStorage.CommitBatch(cs)
}

func TestAdmissionRunsWhileEarlierBatchIsInFlight(t *testing.T) {
	store := &blockStore{MemoryStorage: wfdurable.NewMemory(), enter: make(chan struct{}), release: make(chan struct{})}
	s, err := wfdurable.Open(store)
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	type res struct {
		seq wfdurable.Seq
		id  wfdurable.EntryID
		err error
	}
	aCh := make(chan res, 1)
	go func() {
		var id wfdurable.EntryID
		seq, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
			id = tx.Append(conv, wfdurable.KindUser, 1, userEntry("a"), nil)
			return nil
		})
		aCh <- res{seq, id, err}
	}()
	<-store.enter // first batch is now inside CommitBatch

	bReserved := make(chan wfdurable.EntryID, 1)
	bCh := make(chan res, 1)
	go func() {
		var id wfdurable.EntryID
		seq, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
			id = tx.Append(conv, wfdurable.KindUser, 1, userEntry("b"), nil)
			bReserved <- id
			return nil
		})
		bCh <- res{seq, id, err}
	}()

	select {
	case <-bReserved: // B's callback ran while A's batch was blocked.
	case <-time.After(2 * time.Second):
		t.Fatal("second admission blocked on the first batch")
	}
	close(store.release)
	a, b := <-aCh, <-bCh
	if a.err != nil || b.err != nil {
		t.Fatalf("a=%v b=%v", a.err, b.err)
	}
	if a.id == b.id || a.seq == b.seq {
		t.Fatalf("reserved identity collision: a=%+v b=%+v", a, b)
	}
	if b.seq != a.seq+1 {
		t.Fatalf("seq order a=%d b=%d", a.seq, b.seq)
	}
}

type recordingStore struct {
	*wfdurable.MemoryStorage
	mu      sync.Mutex
	batches [][]wfdurable.Seq
}

func (r *recordingStore) CommitBatch(cs []*wfdurable.Commit) error {
	r.mu.Lock()
	seqs := make([]wfdurable.Seq, len(cs))
	for i, c := range cs {
		seqs[i] = c.Seq
	}
	r.batches = append(r.batches, seqs)
	r.mu.Unlock()
	return r.MemoryStorage.CommitBatch(cs)
}

func TestBatchesPublishInSeqOrderPerStore(t *testing.T) {
	store := &recordingStore{MemoryStorage: wfdurable.NewMemory()}
	coord := wfdurable.NewCoordinator(wfdurable.CoordinatorOptions{MaxInFlight: 64, Workers: 2})
	s, err := wfdurable.OpenWithCoordinator(store, coord)
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	var g errgroup.Group
	for i := 0; i < 64; i++ {
		i := i
		g.Go(func() error {
			_, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
				tx.Append(conv, wfdurable.KindUser, 1, userEntry(string(rune('a'+i%26))), nil)
				return nil
			})
			return err
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	batches := store.batches
	store.mu.Unlock()
	if len(batches) == 0 {
		t.Fatal("no batches")
	}
	prev := wfdurable.Seq(0)
	for bi, seqs := range batches {
		for i, seq := range seqs {
			if i > 0 && seq <= seqs[i-1] {
				t.Fatalf("batch %d not sorted: %v", bi, seqs)
			}
			if seq <= prev {
				t.Fatalf("batch %d seq %d <= previous %d", bi, seq, prev)
			}
			prev = seq
		}
	}
}

func TestBackgroundQueueFullWF7012(t *testing.T) {
	coord := wfdurable.NewCoordinator(wfdurable.CoordinatorOptions{MaxInFlight: 1})
	s, err := wfdurable.OpenWithCoordinator(wfdurable.NewMemory(), coord)
	if err != nil {
		t.Fatal(err)
	}
	s.SetPriority(wfdurable.PriorityBackground)
	if err := coord.Acquire(context.Background(), wfdurable.PriorityNormal); err != nil {
		t.Fatal(err)
	}
	_, err = s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		tx.Append(wfdurable.RootConversationID, wfdurable.KindUser, 1, userEntry("x"), nil)
		return nil
	})
	if wfcore.CodeOf(err) != wfcore.WF7012 {
		t.Fatalf("err = %v, want WF7012", err)
	}
	if got := len(s.Entries(wfdurable.RootConversationID)); got != 0 {
		t.Fatalf("rejected commit wrote %d entries", got)
	}
	coord.Release()
}

func TestPendingReqClearedAtPublication(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	var first wfdurable.SubmissionID
	_, err = s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		id, created := tx.Admit(conv, "req-1", "input", "hello")
		if !created {
			t.Fatal("first admit should create")
		}
		first = id
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := s.TestPendingReqCount(); n != 0 {
		t.Fatalf("pendingReq leaked %d entries", n)
	}
	_, err = s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		id, created := tx.Admit(conv, "req-1", "input", "hello")
		if created || id != first {
			t.Fatalf("duplicate admit = %v %v, want %v", id, created, first)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
