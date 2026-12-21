package wfdurable_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func openSession(t *testing.T, dir string) *wfdurable.Session {
	t.Helper()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	s, err := mgr.Open("compact")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// seed writes two turns: user/assistant/call/result/assistant.
func seed(t *testing.T, s *wfdurable.Session, turns int) {
	t.Helper()
	ctx := context.Background()
	conv := wfdurable.RootConversationID
	for i := 0; i < turns; i++ {
		if _, err := s.AppendUser(ctx, conv, "task"); err != nil {
			t.Fatal(err)
		}
		call := message.ItemToolCall{ID: message.ToolCallID("c" + string(rune('a'+i))), Name: "read", Arguments: json.RawMessage(`{"path":"x"}`)}
		asst := message.ItemAssistant{Stop: message.StopToolUse, Content: []message.AssistantBlock{{Type: "text", Text: "step"}}}
		if _, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
			tx.Append(conv, wfdurable.KindAssistant, 1, []message.Message{asst, call}, nil)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
			tx.Append(conv, wfdurable.KindToolResult, 1, []message.Message{
				message.ItemToolResult{ID: call.ID, Content: []message.Content{{Type: "text", Text: strings.Repeat("x\n", 20)}}},
			}, nil)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// A compaction event rewrites the view as [head user, summary, runtime, tail]
// and survives a reopen.
func TestCompactionProjectionAndReopen(t *testing.T) {
	dir := t.TempDir()
	s := openSession(t, dir)
	seed(t, s, 2)
	conv := wfdurable.RootConversationID

	before, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) < 6 {
		t.Fatalf("history = %d", len(before))
	}
	head := before[0]
	firstKept := 4 // second user message index in the derived view
	log := s.ConversationLog(conv)
	ev := wfcore.CompactionEvent{
		Summary:      "## Goal\n\ncompacted",
		RuntimeState: "<runtime-state/>",
		FirstKept:    firstKept,
		TokensBefore: 100,
		TokensAfter:  40,
		Trigger:      "auto",
		Mode:         "summary",
		Level:        1,
	}
	if err := log.RecordCompaction(1, ev); err != nil {
		t.Fatal(err)
	}
	after, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 3+len(before)-firstKept {
		t.Fatalf("view = %d items, want %d", len(after), 3+len(before)-firstKept)
	}
	if !reflect.DeepEqual(after[0], head) {
		t.Fatalf("head changed:\n%#v\n%#v", after[0], head)
	}
	for i := firstKept; i < len(before); i++ {
		if !reflect.DeepEqual(after[3+i-firstKept], before[i]) {
			t.Fatalf("tail %d changed", i)
		}
	}
	sum, ok := after[1].(message.ItemSummary)
	if !ok || sum.Text != ev.Summary {
		t.Fatalf("summary = %#v", after[1])
	}
	if u, ok := after[2].(message.ItemUser); !ok || u.ID != "runtime-state" {
		t.Fatalf("runtime state = %#v", after[2])
	}
	if _, err := message.ToGoAIMessages(after); err != nil {
		t.Fatalf("compacted view is not wire-mappable: %v", err)
	}

	// Reopen: the projection is derived, not stored.
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s2, err := mgr.Open("compact")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s2.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(after) {
		t.Fatalf("reopen view = %d, want %d", len(again), len(after))
	}
	a, _ := json.Marshal(again)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatalf("reopen view differs:\n%s\n%s", a, b)
	}
}

// A reset after the compaction voids it.
func TestResetVoidsCompaction(t *testing.T) {
	s := openSession(t, t.TempDir())
	seed(t, s, 2)
	conv := wfdurable.RootConversationID
	log := s.ConversationLog(conv)
	if err := log.RecordCompaction(1, wfcore.CompactionEvent{Summary: "old", FirstKept: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindReset, 2, nil, nil)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(context.Background(), conv, "fresh"); err != nil {
		t.Fatal(err)
	}
	view, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	if len(view) != 1 {
		t.Fatalf("reset should clear the view, got %d items", len(view))
	}
	if _, ok := view[0].(message.ItemSummary); ok {
		t.Fatal("summary survived a reset")
	}
}

// Compaction entries are durable facts: the log keeps every original entry.
func TestCompactionKeepsOriginalEntries(t *testing.T) {
	dir := t.TempDir()
	s := openSession(t, dir)
	seed(t, s, 2)
	conv := wfdurable.RootConversationID
	n := len(s.Entries(conv))
	if err := s.ConversationLog(conv).RecordCompaction(1, wfcore.CompactionEvent{Summary: "s", FirstKept: 1}); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Entries(conv)); got != n+1 {
		t.Fatalf("entries = %d, want %d", got, n+1)
	}
	if _, err := os.Stat(filepath.Join(dir, "compact.db")); err != nil {
		t.Fatalf("session db: %v", err)
	}
}
