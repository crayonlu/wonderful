package wfdurable_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Follow-up messages must be committed in the same entry as the tool results,
// so the request rebuilt from the log is the same one that was sent.
func TestFollowUpsPersistWithResults(t *testing.T) {
	dir := t.TempDir()
	s := openSession(t, dir)
	conv := wfdurable.RootConversationID
	ctx := context.Background()
	if _, err := s.AppendUser(ctx, conv, "go"); err != nil {
		t.Fatal(err)
	}
	log := s.ConversationLog(conv)
	gen := message.Generation(1)
	call := message.ItemToolCall{ID: "c1", Name: "run_shell", Arguments: []byte(`{"command":"make"}`), Gen: gen}
	if err := log.RecordAssistant(gen, message.ItemAssistant{
		Gen: gen, Stop: message.StopToolUse,
		Content: []message.AssistantBlock{{Type: "text", Text: "running make"}},
	}, []message.ItemToolCall{call}); err != nil {
		t.Fatal(err)
	}
	results := []message.ItemToolResult{{
		ID: "c1", Gen: gen, Content: []message.Content{{Type: "text", Text: "result"}},
	}}
	followUps := []message.Message{message.ItemUser{
		ID: "fu1", Gen: gen, Content: []message.Content{{Type: "text", Text: "then run the tests"}},
	}}
	if err := log.RecordToolResultsWithFollowUps(gen, results, followUps); err != nil {
		t.Fatal(err)
	}
	msgs, err := log.Messages()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 5 {
		t.Fatalf("messages = %d, want 5: %+v", len(msgs), msgs)
	}
	tr, ok := msgs[3].(message.ItemToolResult)
	if !ok || tr.ID != "c1" {
		t.Fatalf("msgs[3] = %T %+v", msgs[3], msgs[3])
	}
	fu, ok := msgs[4].(message.ItemUser)
	if !ok || fu.ID != "fu1" {
		t.Fatalf("msgs[4] = %T %+v", msgs[4], msgs[4])
	}

	// Reopening the store must reproduce the identical view.
	s2 := openSession(t, dir)
	defer s2.Close()
	msgs2, err := s2.ConversationLog(conv).Messages()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs2) != len(msgs) {
		t.Fatalf("replayed %d messages, want %d", len(msgs2), len(msgs))
	}
	if fu2, ok := msgs2[4].(message.ItemUser); !ok || fu2.ID != "fu1" {
		t.Fatalf("replayed msgs[4] = %T %+v", msgs2[4], msgs2[4])
	}
}
