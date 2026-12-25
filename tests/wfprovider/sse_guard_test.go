package wfprovider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func sseServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func collectStream(t *testing.T, req *wfcore.Request) ([]wfcore.Delta, error) {
	t.Helper()
	p := providerStream()
	st, err := p.Stream(context.Background(), req)
	if err != nil {
		return nil, err
	}
	var out []wfcore.Delta
	for {
		d, ok, err := st.Next()
		if err != nil {
			return out, err
		}
		if !ok {
			return out, nil
		}
		out = append(out, d)
	}
}

// A stream whose data frames are malformed JSON (goai silently skips them)
// must not be reported as a clean end_turn with empty text.
func TestBadSSEFramesYieldWF2004NotEmptyStop(t *testing.T) {
	s := sseServer(t, "data: {not-json-at-all\n\ndata: {also-bad\n\n")
	resetAndRegister(t, "m-bad-sse", s.URL, "k")
	_, err := collectStream(t, &wfcore.Request{
		Model: "m-bad-sse", WireFormat: message.WireOpenAIChatCompletions,
		Messages:   []message.Message{message.ItemUser{Content: []message.Content{{Type: "text", Text: "hi"}}}},
		MaxRetries: 0,
	})
	if wfcore.CodeOf(err) != wfcore.WF2004 {
		t.Fatalf("err = %v, want WF2004", err)
	}
}

// A stream cut off after text but before finish_reason must also be treated as
// incomplete (WF2004) rather than a normal completed stop.
func TestStreamMissingFinishAfterTextIsIncomplete(t *testing.T) {
	sse := `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"half"}}]}

data: [DONE]

`
	s := sseServer(t, sse)
	resetAndRegister(t, "m-cut", s.URL, "k")
	_, err := collectStream(t, &wfcore.Request{
		Model: "m-cut", WireFormat: message.WireOpenAIChatCompletions,
		Messages:   []message.Message{message.ItemUser{Content: []message.Content{{Type: "text", Text: "hi"}}}},
		MaxRetries: 0,
	})
	if wfcore.CodeOf(err) != wfcore.WF2004 {
		t.Fatalf("err = %v, want WF2004", err)
	}
}

// Malformed tool-call JSON is never collapsed into an empty {} object.
func TestMalformedToolArgsNotReplacedWithEmptyObject(t *testing.T) {
	sse := `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"write","arguments":"{\"path\":"}}]}}]}

data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	s := sseServer(t, sse)
	resetAndRegister(t, "m-badargs", s.URL, "k")
	deltas, err := collectStream(t, &wfcore.Request{
		Model: "m-badargs", WireFormat: message.WireOpenAIChatCompletions,
		Messages:   []message.Message{message.ItemUser{Content: []message.Content{{Type: "text", Text: "hi"}}}},
		MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	var found *message.ItemToolCall
	for _, d := range deltas {
		if d.ToolCall != nil {
			found = d.ToolCall
		}
	}
	if found == nil {
		t.Fatal("no tool call delta emitted")
	}
	got := strings.TrimSpace(string(found.Arguments))
	if got == "" || got == "{}" || strings.Contains(got, `"path":null`) {
		t.Fatalf("malformed arguments collapsed: %s", got)
	}
	// Converted to provider wire input, the outer request must still be JSON-marshalable.
	if _, err := message.ToGoAIMessages([]message.Message{*found}); err != nil {
		t.Fatalf("ToGoAIMessages failed: %v", err)
	}
}

// Anthropic native round trip: one assistant turn with text + two tool_use
// blocks must re-encode to ONE assistant message followed by ONE user message
// holding both tool_results (no adjacent assistant messages).
func TestAnthropicParallelToolRoundTripWireShape(t *testing.T) {
	blocks := []string{
		`{"type":"message_start","message":{"id":"m1","model":"claude-test","usage":{"input_tokens":10}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"looking"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"t1","name":"read","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a\"}"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"t2","name":"read","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"b\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":8}}`,
		`{"type":"message_stop"}`,
	}
	sse := "data: " + strings.Join(blocks, "\n\ndata: ") + "\n\n"
	var secondBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"tool_result"`) {
			secondBody = b
			w.Header().Set("content-type", "text/event-stream")
			_, _ = w.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m2\",\"model\":\"claude-test\",\"usage\":{\"input_tokens\":30}}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"done\"}}\n\nevent: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(sse))
	}))
	defer srv.Close()

	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	cfg := &wfprovider.ProviderConfig{Providers: map[string]wfprovider.ProviderSpec{
		"ant2": {Name: "ant2", Kind: "anthropic", BaseURL: srv.URL, Wire: message.WireAnthropicMessages, Model: "claude-test", Credential: "ant2/key"},
	}}
	store := mapStore{m: map[wfcore.CredentialRef]string{"ant2/key": "k"}}
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatal(err)
	}
	p := providerStream()

	st, err := p.Stream(context.Background(), &wfcore.Request{
		Model: "claude-test", WireFormat: message.WireAnthropicMessages,
		Messages: []message.Message{message.ItemUser{ID: "u1", Content: []message.Content{{Type: "text", Text: "go"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	asst := message.ItemAssistant{Stop: message.StopEndTurn}
	var calls []message.ItemToolCall
	for {
		d, ok, err := st.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if d.Text != "" {
			asst.Content = append(asst.Content, message.AssistantBlock{Type: "text", Text: d.Text})
		}
		if d.ToolCall != nil {
			calls = append(calls, *d.ToolCall)
		}
		if d.FinishReason != "" {
			asst.Stop = d.FinishReason
		}
	}
	if len(calls) != 2 {
		t.Fatalf("tool calls = %d, want 2", len(calls))
	}

	// Build the canonical history the same way the engine/durable log does.
	hist := []message.Message{
		message.ItemUser{ID: "u1", Content: []message.Content{{Type: "text", Text: "go"}}},
		asst,
		calls[0], calls[1],
		message.ItemToolResult{ID: calls[0].ID, Content: []message.Content{{Type: "text", Text: "A"}}},
		message.ItemToolResult{ID: calls[1].ID, Content: []message.Content{{Type: "text", Text: "B"}}},
	}
	st2, err := p.Stream(context.Background(), &wfcore.Request{
		Model: "claude-test", WireFormat: message.WireAnthropicMessages, Messages: hist,
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, ok, err := st2.Next()
		if err != nil || !ok {
			break
		}
	}
	if len(secondBody) == 0 {
		t.Fatal("second Anthropic request with tool_result was not sent")
	}
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(secondBody, &req); err != nil {
		t.Fatal(err)
	}
	var roles []string
	var asstBlocks, userBlocks []string
	for _, m := range req.Messages {
		roles = append(roles, m.Role)
		if m.Role == "assistant" {
			for _, c := range m.Content {
				asstBlocks = append(asstBlocks, c.Type)
			}
		}
		if m.Role == "user" && len(m.Content) == 2 && m.Content[0].Type == "tool_result" {
			for _, c := range m.Content {
				userBlocks = append(userBlocks, c.Type)
			}
		}
	}
	if strings.Join(roles, ",") != "user,assistant,user" {
		t.Fatalf("Anthropic wire roles = %v (%s)", roles, secondBody)
	}
	if strings.Join(asstBlocks, ",") != "text,tool_use,tool_use" {
		t.Fatalf("assistant blocks = %v, want [text tool_use tool_use]", asstBlocks)
	}
	if strings.Join(userBlocks, ",") != "tool_result,tool_result" {
		t.Fatalf("user tool_result blocks = %v", userBlocks)
	}
}
