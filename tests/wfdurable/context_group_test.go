package wfdurable_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/zendev-sh/goai/provider"
)

// A parallel tool batch committed via ConversationLog must derive through
// Context() (after SQLite close/reopen) to the same wire sequence as live:
// one assistant carrying all calls followed by results in call order.
// Partial batches recovered after a crash keep their real results once.
func TestContextParallelBatchOrderAndPartialRecovery(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Open("grp")
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	log := s.ConversationLog(conv)
	_, _ = s.AppendUser(ctx, conv, "run parallel")
	a := message.ItemAssistant{Stop: message.StopToolUse, Content: []message.AssistantBlock{{Type: "text", Text: "2 calls"}}}
	c1 := message.ItemToolCall{ID: "c1", Name: "read", Arguments: json.RawMessage(`{"p":"a"}`)}
	c2 := message.ItemToolCall{ID: "c2", Name: "read", Arguments: json.RawMessage(`{"p":"b"}`)}
	if err := log.RecordAssistant(1, a, []message.ItemToolCall{c1, c2}); err != nil {
		t.Fatal(err)
	}
	// Crash after only c1's result is recorded.
	if err := log.RecordToolResults(1, []message.ItemToolResult{{ID: "c1", Content: []message.Content{{Type: "text", Text: "real-a"}}}}); err != nil {
		t.Fatal(err)
	}
	_ = mgr.Close()

	// Reopen a fresh manager from disk: Recover closes the interrupted turn.
	mgr, err = wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Close() }()
	s, err = mgr.Open("grp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recover(ctx, conv); err != nil {
		t.Fatal(err)
	}
	msgs, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := message.ToGoAIMessages(msgs)
	if err != nil {
		t.Fatal(err)
	}
	// Expect: user, assistant(tc c1, c2), tool(results for c1 and c2).
	if len(wire) != 3 {
		t.Fatalf("wire messages = %d, want 3 (user, assistant, tool)", len(wire))
	}
	if wire[1].Role != provider.RoleAssistant {
		t.Fatalf("wire[1] role = %s", wire[1].Role)
	}
	var callIDs, resultIDs []string
	for _, p := range wire[1].Content {
		if p.Type == provider.PartToolCall {
			callIDs = append(callIDs, p.ToolCallID)
		}
	}
	if wire[2].Role != provider.RoleTool {
		t.Fatalf("wire[2] role = %s (parallel batch was split)", wire[2].Role)
	}
	for _, p := range wire[2].Content {
		if p.Type == provider.PartToolResult {
			resultIDs = append(resultIDs, p.ToolCallID)
		}
	}
	if len(callIDs) != 2 || callIDs[0] != "c1" || callIDs[1] != "c2" {
		t.Fatalf("call order = %v, want [c1 c2]", callIDs)
	}
	if len(resultIDs) != 2 || resultIDs[0] != "c1" || resultIDs[1] != "c2" {
		t.Fatalf("result order = %v, want [c1 c2] once each", resultIDs)
	}
	if got := wire[2].Content[0].ToolOutput; got != "real-a" {
		t.Fatalf("first result replaced with synthesized: %q", got)
	}
}
