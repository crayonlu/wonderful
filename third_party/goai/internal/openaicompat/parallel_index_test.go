package openaicompat

import (
	"strings"
	"testing"

	"github.com/zendev-sh/goai/internal/sse"
	"github.com/zendev-sh/goai/provider"
)

// parseToolCalls runs one scripted SSE stream through ParseStream and returns
// the finalized tool-call chunks in emission order.
func parseToolCalls(t *testing.T, input string) []provider.StreamChunk {
	t.Helper()
	scanner := sse.NewScanner(strings.NewReader(input))
	out := make(chan provider.StreamChunk, 64)
	go ParseStream(t.Context(), scanner, out)
	var calls []provider.StreamChunk
	for chunk := range out {
		if chunk.Type == provider.ChunkToolCall {
			calls = append(calls, chunk)
		}
	}
	return calls
}

// A gateway that omits tool_calls[].index (every parallel call arrives at the
// implicit index 0) must still yield one distinct finalized call per id, with
// each call's argument fragments kept separate.
func TestParseStream_ParallelToolCallsOmittedIndex(t *testing.T) {
	input := `data: {"choices":[{"delta":{"tool_calls":[{"id":"call_a","type":"function","function":{"name":"read","arguments":""}}]},"index":0}]}
data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"path\":\"a.go\"}"}}]},"index":0}]}
data: {"choices":[{"delta":{"tool_calls":[{"id":"call_b","type":"function","function":{"name":"glob","arguments":""}}]},"index":0}]}
data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"pattern\":\"*.go\"}"}}]},"index":0}]}
data: {"choices":[{"delta":{},"finish_reason":"tool_calls","index":0}]}
data: [DONE]
`
	calls := parseToolCalls(t, input)
	if len(calls) != 2 {
		t.Fatalf("finalized calls = %d, want 2 (parallel calls merged?): %+v", len(calls), calls)
	}
	if calls[0].ToolCallID != "call_a" || calls[0].ToolName != "read" || calls[0].ToolInput != `{"path":"a.go"}` {
		t.Fatalf("call[0] = %+v", calls[0])
	}
	if calls[1].ToolCallID != "call_b" || calls[1].ToolName != "glob" || calls[1].ToolInput != `{"pattern":"*.go"}` {
		t.Fatalf("call[1] = %+v", calls[1])
	}
}

// The same tool name with distinct ids also splits: the id, not the name, is
// the identity.
func TestParseStream_ParallelSameNameOmittedIndex(t *testing.T) {
	input := `data: {"choices":[{"delta":{"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"path\":\"x\"}"}}]},"index":0}]}
data: {"choices":[{"delta":{"tool_calls":[{"id":"call_2","type":"function","function":{"name":"read","arguments":"{\"path\":\"y\"}"}}]},"index":0}]}
data: {"choices":[{"delta":{},"finish_reason":"tool_calls","index":0}]}
data: [DONE]
`
	calls := parseToolCalls(t, input)
	if len(calls) != 2 {
		t.Fatalf("finalized calls = %d, want 2: %+v", len(calls), calls)
	}
	if calls[0].ToolCallID != "call_1" || calls[0].ToolInput != `{"path":"x"}` {
		t.Fatalf("call[0] = %+v", calls[0])
	}
	if calls[1].ToolCallID != "call_2" || calls[1].ToolInput != `{"path":"y"}` {
		t.Fatalf("call[1] = %+v", calls[1])
	}
}

// Correctly indexed parallel calls keep their declared order and are never
// split apart by the gap handling.
func TestParseStream_ParallelToolCallsWithIndexes(t *testing.T) {
	input := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"read","arguments":""}}]},"index":0}]}
data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c1","type":"function","function":{"name":"glob","arguments":""}}]},"index":0}]}
data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":\"a\"}"}}]},"index":0}]}
data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{\"pattern\":\"*\"}"}}]},"index":0}]}
data: {"choices":[{"delta":{},"finish_reason":"tool_calls","index":0}]}
data: [DONE]
`
	calls := parseToolCalls(t, input)
	if len(calls) != 2 {
		t.Fatalf("finalized calls = %d, want 2: %+v", len(calls), calls)
	}
	if calls[0].ToolCallID != "c0" || calls[0].ToolInput != `{"path":"a"}` {
		t.Fatalf("call[0] = %+v", calls[0])
	}
	if calls[1].ToolCallID != "c1" || calls[1].ToolInput != `{"pattern":"*"}` {
		t.Fatalf("call[1] = %+v", calls[1])
	}
}
