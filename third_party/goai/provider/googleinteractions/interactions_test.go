package googleinteractions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zendev-sh/goai/provider"
)

// Wire fixtures follow pi's packages/ai/test/google-interactions.test.ts.

func frame(eventType string, data string) string {
	return "event: " + eventType + "\ndata: " + data + "\n\n"
}

func TestGoogleInteractionsStreamsThoughtTextAndFunctionCall(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	frames := []string{
		frame("step.start", `{"event_type":"step.start","index":0,"step":{"type":"thought"}}`),
		frame("step.delta", `{"event_type":"step.delta","index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"Need the file."}}}`),
		frame("step.delta", `{"event_type":"step.delta","index":0,"delta":{"type":"thought_signature","signature":"c2ln"}}`),
		frame("step.stop", `{"event_type":"step.stop","index":0}`),
		frame("step.start", `{"event_type":"step.start","index":1,"step":{"type":"model_output"}}`),
		frame("step.delta", `{"event_type":"step.delta","index":1,"delta":{"type":"text","text":"Reading it."}}`),
		frame("step.stop", `{"event_type":"step.stop","index":1}`),
		frame("step.start", `{"event_type":"step.start","index":2,"step":{"type":"function_call","id":"call_1","name":"read_file","arguments":{}}}`),
		frame("step.delta", `{"event_type":"step.delta","index":2,"delta":{"type":"arguments_delta","arguments":"{\"path\":"}}`),
		frame("step.delta", `{"event_type":"step.delta","index":2,"delta":{"type":"arguments_delta","arguments":"\"a.py\"}"}}`),
		frame("step.stop", `{"event_type":"step.stop","index":2}`),
		frame("interaction.completed", `{"event_type":"interaction.completed","interaction":{"status":"requires_action","usage":{"total_tokens":184,"total_input_tokens":114,"total_cached_tokens":10,"total_output_tokens":26,"total_thought_tokens":44}}}`),
		"event: done\ndata: [DONE]\n\n",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, strings.Join(frames, ""))
	}))
	defer srv.Close()

	m := Chat("gemini-4-hydrogen", WithAPIKey("token"), WithBaseURL(srv.URL))
	sr, err := m.DoStream(context.Background(), provider.GenerateParams{
		System: "Be brief.",
		Tools:  []provider.ToolDefinition{{Name: "read_file", Description: "Read a file", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)}},
		Messages: []provider.Message{
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Hi"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var text, reasoning strings.Builder
	var toolCalls []provider.ToolCall
	var finish provider.FinishReason
	var usage provider.Usage
	for ch := range sr.Stream {
		switch ch.Type {
		case provider.ChunkText:
			text.WriteString(ch.Text)
		case provider.ChunkReasoning:
			reasoning.WriteString(ch.Text)
		case provider.ChunkToolCall:
			toolCalls = append(toolCalls, provider.ToolCall{ID: ch.ToolCallID, Name: ch.ToolName, Input: json.RawMessage(ch.ToolInput)})
		case provider.ChunkFinish:
			finish, usage = ch.FinishReason, ch.Usage
		case provider.ChunkError:
			t.Fatalf("stream error: %v", ch.Error)
		}
	}
	if reasoning.String() != "Need the file." {
		t.Fatalf("reasoning = %q", reasoning.String())
	}
	if text.String() != "Reading it." {
		t.Fatalf("text = %q", text.String())
	}
	if len(toolCalls) != 1 || toolCalls[0].ID != "call_1" || toolCalls[0].Name != "read_file" || string(toolCalls[0].Input) != `{"path":"a.py"}` {
		t.Fatalf("tool calls = %+v", toolCalls)
	}
	if finish != provider.FinishToolCalls {
		t.Fatalf("finish = %q", finish)
	}
	if usage.InputTokens != 104 || usage.CacheReadTokens != 10 || usage.OutputTokens != 70 || usage.ReasoningTokens != 44 || usage.TotalTokens != 184 {
		t.Fatalf("usage = %+v", usage)
	}
	if gotPath != "/interactions:createPerUserQuota" || gotAuth != "Bearer token" {
		t.Fatalf("path=%q auth=%q", gotPath, gotAuth)
	}
	if gotBody["model"] != "gemini-4-hydrogen" || gotBody["store"] != false || gotBody["stream"] != true {
		t.Fatalf("body = %v", gotBody)
	}
	if gotBody["system_instruction"] != "Be brief." {
		t.Fatalf("system_instruction = %v", gotBody["system_instruction"])
	}
	tools, _ := gotBody["tools"].([]any)
	tool0, _ := tools[0].(map[string]any)
	if len(tools) != 1 || tool0["type"] != "function" || tool0["name"] != "read_file" || tool0["description"] != "Read a file" {
		t.Fatalf("tools = %v", tools)
	}
	input, _ := gotBody["input"].([]any)
	u0, _ := input[0].(map[string]any)
	if u0["type"] != "user_input" {
		t.Fatalf("input = %v", input)
	}
}

func TestGoogleInteractionsReplaysHistoryAsSteps(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, frame("step.start", `{"event_type":"step.start","index":0,"step":{"type":"model_output"}}`)+
			frame("step.delta", `{"event_type":"step.delta","index":0,"delta":{"type":"text","text":"Hello"}}`)+
			frame("step.stop", `{"event_type":"step.stop","index":0}`)+
			frame("interaction.completed", `{"event_type":"interaction.completed","interaction":{"status":"completed"}}`))
	}))
	defer srv.Close()

	m := Chat("gemini-4-hydrogen", WithAPIKey("token"), WithBaseURL(srv.URL))
	res, err := m.DoGenerate(context.Background(), provider.GenerateParams{
		Messages: []provider.Message{
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Hi"}}},
			{Role: provider.RoleAssistant, Content: []provider.Part{
				{Type: provider.PartText, Text: "Calling."},
				{Type: provider.PartToolCall, ToolCallID: "call_1", ToolName: "read", ToolInput: json.RawMessage(`{"path":"a.txt"}`)},
			}},
			{Role: provider.RoleTool, Content: []provider.Part{{Type: provider.PartToolResult, ToolCallID: "call_1", ToolOutput: "contents"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Hello" || res.FinishReason != provider.FinishStop {
		t.Fatalf("result = %+v", res)
	}
	input, _ := gotBody["input"].([]any)
	if len(input) != 5 {
		t.Fatalf("steps = %d: %v", len(input), input)
	}
	wantTypes := []string{"user_input", "model_output", "thought", "function_call", "function_result"}
	for i, want := range wantTypes {
		step, _ := input[i].(map[string]any)
		if step["type"] != want {
			t.Fatalf("step[%d] = %v, want %s", i, step, want)
		}
	}
	fc, _ := input[3].(map[string]any)
	if fc["id"] != "call_1" || fc["name"] != "read" {
		t.Fatalf("function_call = %v", fc)
	}
	fr, _ := input[4].(map[string]any)
	if fr["call_id"] != "call_1" || fr["result"] != "contents" {
		t.Fatalf("function_result = %v", fr)
	}
}

func TestGoogleInteractionsStreamWithoutCompletedIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, frame("step.start", `{"event_type":"step.start","index":0,"step":{"type":"model_output"}}`)+
			frame("step.delta", `{"event_type":"step.delta","index":0,"delta":{"type":"text","text":"Partial"}}`))
	}))
	defer srv.Close()
	m := Chat("gemini-4-hydrogen", WithAPIKey("token"), WithBaseURL(srv.URL))
	sr, err := m.DoStream(context.Background(), provider.GenerateParams{
		Messages: []provider.Message{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Hi"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotErr error
	for ch := range sr.Stream {
		if ch.Type == provider.ChunkError {
			gotErr = ch.Error
		}
	}
	if gotErr == nil || !strings.Contains(gotErr.Error(), "before interaction.completed") {
		t.Fatalf("error = %v", gotErr)
	}
}
