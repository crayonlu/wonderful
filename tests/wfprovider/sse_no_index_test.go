package wfprovider_test

import (
	"bytes"
	"context"
	"github.com/zendev-sh/goai/provider"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// A gateway that omits tool_calls[].index in the SSE stream must still yield
// two distinct canonical tool calls through the shipped provider path; the
// second call's arguments must not be appended to the first.
func TestProviderParallelToolCallsWithoutSSEIndex(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"tool_calls":[{"id":"call_a","type":"function","function":{"name":"read","arguments":""}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"path\":\"a.go\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"id":"call_b","type":"function","function":{"name":"glob","arguments":""}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"pattern\":\"*.go\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
	}, "\n\n") + "\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sse))
	}))
	defer srv.Close()

	resetAndRegister(t, "m-noindex", srv.URL, "k")
	st, err := providerStream().Stream(context.Background(), &wfcore.Request{
		Model: "m-noindex", WireFormat: message.WireOpenAIChatCompletions,
		Messages:   []message.Message{message.ItemUser{Content: []message.Content{{Type: "text", Text: "go"}}}},
		MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	var calls []message.ItemToolCall
	for {
		d, ok, err := st.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if d.ToolCall != nil {
			calls = append(calls, *d.ToolCall)
		}
	}
	if len(calls) != 2 {
		t.Fatalf("canonical tool calls = %d, want 2 (merged?): %+v", len(calls), calls)
	}
	if string(calls[0].ID) != "call_a" || calls[0].Name != "read" || !bytes.Equal(calls[0].Arguments, []byte(`{"path":"a.go"}`)) {
		t.Fatalf("call[0] = %+v", calls[0])
	}
	if string(calls[1].ID) != "call_b" || calls[1].Name != "glob" || !bytes.Equal(calls[1].Arguments, []byte(`{"pattern":"*.go"}`)) {
		t.Fatalf("call[1] = %+v", calls[1])
	}
	// Both calls end up in one canonical assistant turn, so the wire grouping
	// in ToGoAIMessages (covered by tests/wfmessage) sees a single batch.
	hist := []message.Message{
		message.ItemUser{Content: []message.Content{{Type: "text", Text: "go"}}},
		message.ItemAssistant{},
		calls[0], calls[1],
		message.ItemToolResult{ID: calls[0].ID, Content: []message.Content{{Type: "text", Text: "A"}}},
		message.ItemToolResult{ID: calls[1].ID, Content: []message.Content{{Type: "text", Text: "B"}}},
	}
	wire, err := message.ToGoAIMessages(hist)
	if err != nil {
		t.Fatal(err)
	}
	var assistantMsgs, toolMsgs int
	for _, m := range wire {
		switch string(m.Role) {
		case "assistant":
			assistantMsgs++
			if calls := countToolCallParts(m.Content); calls != 2 {
				t.Fatalf("assistant message carries %d tool calls, want 2", calls)
			}
		case "tool":
			toolMsgs++
		}
	}
	if assistantMsgs != 1 || toolMsgs != 1 {
		t.Fatalf("wire shape = %d assistant / %d tool messages, want 1/1", assistantMsgs, toolMsgs)
	}
}

func countToolCallParts(parts []provider.Part) int {
	n := 0
	for _, p := range parts {
		if p.Type == provider.PartToolCall {
			n++
		}
	}
	return n
}
