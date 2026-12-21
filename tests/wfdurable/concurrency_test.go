package wfdurable_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/sync/errgroup"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func userEntry(text string) []message.Message {
	return []message.Message{message.ItemUser{
		Content: []message.Content{{Type: "text", Text: text}}, Gen: 1,
	}}
}

func TestConcurrentCommitsSerializeMemory(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	const writers, perWriter = 16, 20
	var g errgroup.Group
	for w := 0; w < writers; w++ {
		w := w
		g.Go(func() error {
			for i := 0; i < perWriter; i++ {
				if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
					tx.Append(wfdurable.RootConversationID, wfdurable.KindUser, 1,
						userEntry(fmt.Sprintf("w%d-%d", w, i)), nil)
					return nil
				}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	entries := s.Entries(wfdurable.RootConversationID)
	if len(entries) != writers*perWriter {
		t.Fatalf("entries = %d, want %d", len(entries), writers*perWriter)
	}
	seen := map[wfdurable.EntryID]bool{}
	for _, e := range entries {
		if seen[e.ID] {
			t.Fatalf("duplicate entry id %d", e.ID)
		}
		seen[e.ID] = true
	}
	if s.Seq() != wfdurable.Seq(writers*perWriter) {
		t.Fatalf("seq = %d, want %d", s.Seq(), writers*perWriter)
	}
}

func TestConcurrentCommitsSerializeSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	const writers, perWriter = 8, 10
	var g errgroup.Group
	for w := 0; w < writers; w++ {
		w := w
		g.Go(func() error {
			for i := 0; i < perWriter; i++ {
				if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
					tx.Append(wfdurable.RootConversationID, wfdurable.KindUser, 1,
						userEntry(fmt.Sprintf("w%d-%d", w, i)), nil)
					return nil
				}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Entries(wfdurable.RootConversationID)); got != writers*perWriter {
		t.Fatalf("entries = %d", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	s2, err := wfdurable.Open(st2)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s2.Entries(wfdurable.RootConversationID)); got != writers*perWriter {
		t.Fatalf("reopened entries = %d", got)
	}
}

func TestConcurrentRecoverClosesTurnOnce(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 1, userEntry("go"), nil)
		tx.Append(conv, wfdurable.KindAssistant, 1, []message.Message{
			message.ItemAssistant{Gen: 1},
			message.ItemToolCall{ID: "c1", Name: "read", Arguments: json.RawMessage(`{}`), Gen: 1},
		}, nil)
		return nil
	})

	const n = 32
	var results [n]int
	var g errgroup.Group
	for i := 0; i < n; i++ {
		i := i
		g.Go(func() error {
			got, err := s.Recover(context.Background(), conv)
			results[i] = got
			return err
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, got := range results {
		total += got
	}
	if total != 1 {
		t.Fatalf("recovered results total = %d, want 1 (results %v)", total, results)
	}
	entries := s.Entries(conv)
	var ends, recovered int
	for _, e := range entries {
		if e.Kind == wfdurable.KindTurnEnd {
			ends++
			var data map[string]any
			_ = json.Unmarshal(e.Data, &data)
			if data["recovered"] == true {
				recovered++
			}
		}
	}
	if ends != 1 || recovered != 1 {
		t.Fatalf("turn_end=%d recovered=%d, want 1/1", ends, recovered)
	}
}

func TestConcurrentContextReadsSeeCommittedSnapshots(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	var stop atomic.Bool
	var wg sync.WaitGroup
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				msgs, err := s.Context(conv)
				if err != nil {
					t.Errorf("context: %v", err)
					return
				}
				if _, err := wfdurable.Normalize(msgs); err != nil {
					t.Errorf("normalize: %v", err)
					return
				}
			}
		}()
	}
	var g errgroup.Group
	for w := 0; w < 8; w++ {
		w := w
		g.Go(func() error {
			for i := 0; i < 25; i++ {
				if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
					tx.Append(conv, wfdurable.KindUser, 1, userEntry(fmt.Sprintf("%d-%d", w, i)), nil)
					return nil
				}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		stop.Store(true)
		wg.Wait()
		t.Fatal(err)
	}
	stop.Store(true)
	wg.Wait()
}

func TestCommitAfterCloseIsRejected(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		tx.Append(wfdurable.RootConversationID, wfdurable.KindUser, 1, userEntry("late"), nil)
		return nil
	})
	if err == nil {
		t.Fatal("commit after close should fail")
	}
	if got := len(s.Entries(wfdurable.RootConversationID)); got != 0 {
		t.Fatalf("entries = %d, want 0", got)
	}
}

func TestParallelSessionsHaveIndependentWriters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	const sessions, perSession = 8, 40
	ss := make([]*wfdurable.Session, sessions)
	for i := range ss {
		s, err := mgr.Open(fmt.Sprintf("s%d", i))
		if err != nil {
			t.Fatal(err)
		}
		ss[i] = s
	}
	var g errgroup.Group
	for i := range ss {
		i := i
		g.Go(func() error {
			for k := 0; k < perSession; k++ {
				if _, err := ss[i].Commit(context.Background(), func(tx *wfdurable.Tx) error {
					tx.Append(wfdurable.RootConversationID, wfdurable.KindUser, 1,
						userEntry(fmt.Sprintf("%d-%d", i, k)), nil)
					return nil
				}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	ids, err := mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != sessions {
		t.Fatalf("listed %d sessions, want %d", len(ids), sessions)
	}
	for i, s := range ss {
		if got := len(s.Entries(wfdurable.RootConversationID)); got != perSession {
			t.Fatalf("session %d entries = %d, want %d", i, got, perSession)
		}
	}
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}

	mgr2, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr2.Close()
	for i := 0; i < sessions; i++ {
		s, err := mgr2.Open(fmt.Sprintf("s%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if got := len(s.Entries(wfdurable.RootConversationID)); got != perSession {
			t.Fatalf("reopened session %d entries = %d", i, got)
		}
	}
}
