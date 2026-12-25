package wfdurable_test

import (
	"context"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func countRuntimeContext(msgs []message.Message) int {
	n := 0
	for _, m := range msgs {
		if wfdurable.IsRuntimeContext(m) {
			n++
		}
	}
	return n
}

// Multiple runs on one session append fresh runtime-context entries; the
// immutable log keeps all of them, but Context() only surfaces the newest, and
// compaction never mistakes the block for the user's preserved head prompt.
func TestRuntimeContextDeduplicatedAcrossRuns(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Open("ctx-dedup")
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	appendCtx := func(tag string) {
		if _, err := s.AppendUserMessage(ctx, conv, message.ItemUser{
			ID:      wfdurable.RuntimeContextID,
			Content: []message.Content{{Type: "text", Text: "<runtime-context>\n" + tag + "\n</runtime-context>"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AppendUser(ctx, conv, "first task"); err != nil {
		t.Fatal(err)
	}
	appendCtx("date: day-1")
	if _, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindTurnEnd, 1, nil, map[string]any{"kind": "stop"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(ctx, conv, "second task"); err != nil {
		t.Fatal(err)
	}
	appendCtx("date: day-2")

	assertView := func(s *wfdurable.Session) {
		msgs, err := s.Context(conv)
		if err != nil {
			t.Fatal(err)
		}
		if got := countRuntimeContext(msgs); got != 1 {
			t.Fatalf("Context has %d runtime-context blocks, want 1: %+v", got, msgs)
		}
		for _, m := range msgs {
			if u, ok := m.(message.ItemUser); ok && u.ID == wfdurable.RuntimeContextID {
				text := u.Content[0].Text
				if !strings.Contains(text, "date: day-2") || strings.Contains(text, "date: day-1") {
					t.Fatalf("wrong runtime-context block: %s", text)
				}
			}
		}
	}
	assertView(s)

	var logged int
	for _, e := range s.Entries(conv) {
		for _, m := range e.Model {
			if wfdurable.IsRuntimeContext(m) {
				logged++
			}
		}
	}
	if logged != 2 {
		t.Fatalf("immutable log lost entries: %d runtime-context entries", logged)
	}

	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}
	mgr, err = wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Close() }()
	s, err = mgr.Open("ctx-dedup")
	if err != nil {
		t.Fatal(err)
	}
	assertView(s)

	// Record compaction with FirstKept pointing past the first user prompt
	// (index 3 in the deduplicated view: [first task, runtime-context, second task, ...]).
	log := s.ConversationLog(conv)
	before, err := log.Messages()
	if err != nil {
		t.Fatal(err)
	}
	cutIdx := -1
	for i, m := range before {
		if u, ok := m.(message.ItemUser); ok && u.Content[0].Text == "second task" {
			cutIdx = i
			break
		}
	}
	if cutIdx < 0 {
		t.Fatal("no second user task found")
	}
	if err := log.RecordCompaction(2, wfdurableEvent(cutIdx)); err != nil {
		t.Fatal(err)
	}
	after, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) == 0 {
		t.Fatal("empty view after compaction")
	}
	if u, ok := after[0].(message.ItemUser); !ok || u.Content[0].Text != "first task" {
		t.Fatalf("preserved head = %+v, want the real user prompt", after[0])
	}
}

func wfdurableEvent(firstKept int) wfcore.CompactionEvent {
	return wfcore.CompactionEvent{Summary: "summary", FirstKept: firstKept}
}
