package wfmessage_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

func fixedProjection(t *testing.T) message.Projection {
	t.Helper()
	b1 := message.NewTurnBuilder(1)
	_ = b1.Add(message.ItemUser{ID: "u1", Content: []message.Content{{Type: "text", Text: "hello"}}, Gen: 1})
	_ = b1.Add(message.ItemAssistant{ID: "a1", Content: []message.AssistantBlock{{Type: "text", Text: "hi"}}, Stop: message.StopEndTurn, Gen: 1})
	t1, err := b1.Finish()
	if err != nil {
		t.Fatal(err)
	}
	b2 := message.NewTurnBuilder(2)
	_ = b2.AddToolCall(message.ItemToolCall{ID: "call_1", Name: "read_file", Arguments: json.RawMessage(`{"path":"README.md"}`), Gen: 2})
	_ = b2.AddToolResult(message.ItemToolResult{ID: "call_1", Content: []message.Content{{Type: "text", Text: "ok"}}, Gen: 2})
	t2, err := b2.Finish()
	if err != nil {
		t.Fatal(err)
	}
	p, err := message.Project([]message.SessionEvent{{Kind: "turn", Turn: t1}, {Kind: "turn", Turn: t2}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGoldenMessageProjectionV1(t *testing.T) {
	p := fixedProjection(t)
	got, err := json.MarshalIndent(p.Messages(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("..", "testdata", "message", "projection-v1.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden missing (run UPDATE_GOLDEN=1 go test -run TestGoldenMessageProjectionV1): %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("golden mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
