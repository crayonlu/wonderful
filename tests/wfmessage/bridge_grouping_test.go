package wfmessage_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// Parallel tool calls from one turn must serialize as ONE OpenAI assistant
// message carrying every tool_call, followed by the tool results, with no
// empty assistant bubble between them. Driven through goai's real serializer
// over real HTTP against a local SSE server.
func TestParallelToolCallsSerializeAsSingleAssistantTurn(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)))
	msgs := []message.Message{
		message.ItemUser{Content: []message.Content{{Type: "text", Text: "inspect workspace"}}},
		message.ItemAssistant{Content: []message.AssistantBlock{{Type: "text", Text: "checking"}}},
		message.ItemToolCall{ID: "c1", Name: "list_dir", Arguments: json.RawMessage(`{"path":"."}`)},
		message.ItemToolCall{ID: "c2", Name: "glob", Arguments: json.RawMessage(`{"pattern":"*"}`)},
		message.ItemToolResult{ID: "c1", Content: []message.Content{{Type: "text", Text: "file-a"}}},
		message.ItemToolResult{ID: "c2", Content: []message.Content{{Type: "text", Text: "file-b"}}},
		// Pure-reasoning assistant bubble after tool results must not serialize as an empty assistant object.
		message.ItemAssistant{Content: []message.AssistantBlock{{Type: "reasoning", Text: "internal thought"}}},
	}

	wire, err := message.ToGoAIMessages(msgs)
	if err != nil {
		t.Fatal(err)
	}
	lm := openai.Chat("test-model", openai.WithBaseURL(p.BaseURL()), openai.WithAPIKey("k"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := goai.StreamText(ctx, lm,
		goai.WithMessages(wire...),
		goai.WithProviderOptions(map[string]any{"useResponsesAPI": false}))
	if err != nil {
		t.Fatal(err)
	}
	for range st.Stream() {
	}
	bodies := p.Bodies()
	if len(bodies) != 1 {
		t.Fatalf("bodies = %d", len(bodies))
	}
	var body struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, m := range body.Messages {
		r := m["role"].(string)
		roles = append(roles, r)
		if r == "assistant" {
			tc, ok := m["tool_calls"].([]any)
			if !ok || len(tc) != 2 {
				t.Fatalf("assistant message missing grouped tool_calls: %v", m)
			}
			if m["content"] != "checking" {
				t.Fatalf("assistant content lost when merged with tool calls: %v", m)
			}
		}
	}
	wantRoles := []string{"user", "assistant", "tool", "tool"}
	if strings.Join(roles, ",") != strings.Join(wantRoles, ",") {
		t.Fatalf("wire roles = %v, want %v", roles, wantRoles)
	}
}

// User items stay distinct on OpenAI-compatible wires (goai's Anthropic path
// merges adjacent roles itself), so exact user prompts like "/compact" are not
// glued to injected context blocks.
func TestConsecutiveUsersStayDistinctOnOpenAI(t *testing.T) {
	wire, err := message.ToGoAIMessages([]message.Message{
		message.ItemUser{Content: []message.Content{{Type: "text", Text: "prompt one"}}},
		message.ItemUser{ID: "ctx", Content: []message.Content{{Type: "text", Text: "context block"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) != 2 || wire[0].Content[0].Text != "prompt one" {
		t.Fatalf("expected two distinct user messages, got %+v", wire)
	}
}
