package wfdurable_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func benchCommit(b *testing.B, s *wfdurable.Session, n int) {
	b.Helper()
	msgs := []message.Message{message.ItemUser{
		Content: []message.Content{{Type: "text", Text: fmt.Sprintf("row-%d", n)}}, Gen: 1,
	}}
	if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		tx.Append(wfdurable.RootConversationID, wfdurable.KindUser, 1, msgs, nil)
		return nil
	}); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkSingleSessionCommit(b *testing.B) {
	st, err := wfdurable.OpenSQLite(filepath.Join(b.TempDir(), "one.db"))
	if err != nil {
		b.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchCommit(b, s, i)
	}
}

func BenchmarkSharedSessionParallelCommit(b *testing.B) {
	st, err := wfdurable.OpenSQLite(filepath.Join(b.TempDir(), "shared.db"))
	if err != nil {
		b.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	var seq atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			benchCommit(b, s, int(seq.Add(1)))
		}
	})
}

func BenchmarkParallelSessionsCommit(b *testing.B) {
	mgr, err := wfdurable.OpenManager(filepath.Join(b.TempDir(), "sessions"))
	if err != nil {
		b.Fatal(err)
	}
	defer mgr.Close()
	const sessions = 8
	ss := make([]*wfdurable.Session, sessions)
	for i := range ss {
		s, err := mgr.Open(fmt.Sprintf("s%d", i))
		if err != nil {
			b.Fatal(err)
		}
		ss[i] = s
	}
	var seq atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := int(seq.Add(1))
			benchCommit(b, ss[n%sessions], n)
		}
	})
}

func BenchmarkTwoConversationsOneSession(b *testing.B) {
	st, err := wfdurable.OpenSQLite(filepath.Join(b.TempDir(), "two.db"))
	if err != nil {
		b.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	convs := []wfdurable.ConversationID{wfdurable.RootConversationID, 2}
	var seq atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := int(seq.Add(1))
			msg := []message.Message{message.ItemUser{
				Content: []message.Content{{Type: "text", Text: fmt.Sprintf("row-%d", n)}}, Gen: 1,
			}}
			if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
				tx.Append(convs[n%2], wfdurable.KindUser, 1, msg, nil)
				return nil
			}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
