package pi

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

// Wire fixtures follow pi's packages/ai/test/pi-messages.test.ts.

func TestPiMessagesStreamsTextAndToolCall(t *testing.T) {
	var gotURL, gotAuth, gotCustom string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCustom = r.Header.Get("X-Custom")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"start"}`,
			`{"type":"text_start","contentIndex":0}`,
			`{"type":"text_delta","contentIndex":0,"delta":"Hel"}`,
			`{"type":"text_delta","contentIndex":0,"delta":"lo"}`,
			`{"type":"text_end","contentIndex":0,"content":"Hello"}`,
			`{"type":"toolcall_start","contentIndex":1,"id":"call_1","toolName":"read"}`,
			`{"type":"toolcall_delta","contentIndex":1,"delta":"{\"path\":"}`,
			`{"type":"toolcall_delta","contentIndex":1,"delta":"\"a.txt\"}"}`,
			`{"type":"toolcall_end","contentIndex":1,"toolCall":{"type":"toolCall","id":"call_1","name":"read","arguments":{"path":"a.txt"}}}`,
			`{"type":"done","reason":"toolUse","usage":{"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"totalTokens":15},"responseId":"resp_1","responseModel":"claude-opus-5-5"}`,
		}
		for _, e := range events {
			fmt.Fprintf(w, "data: %s\n\n", e)
		}
	}))
	defer srv.Close()

	m := Chat("auto", WithAPIKey("test-key"), WithBaseURL(srv.URL+"/v1"), WithHeaders(map[string]string{"X-Custom": "1"}))
	temp := 0.5
	sr, err := m.DoStream(context.Background(), provider.GenerateParams{
		Messages:        []provider.Message{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Hello"}}}},
		MaxOutputTokens: 100,
		Temperature:     &temp,
		ToolChoice:      "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	var toolCalls []provider.ToolCall
	var finish provider.FinishReason
	var usage provider.Usage
	var resp provider.ResponseMetadata
	for ch := range sr.Stream {
		switch ch.Type {
		case provider.ChunkText:
			text.WriteString(ch.Text)
		case provider.ChunkToolCall:
			toolCalls = append(toolCalls, provider.ToolCall{ID: ch.ToolCallID, Name: ch.ToolName, Input: json.RawMessage(ch.ToolInput)})
		case provider.ChunkFinish:
			finish, usage, resp = ch.FinishReason, ch.Usage, ch.Response
		case provider.ChunkError:
			t.Fatalf("stream error: %v", ch.Error)
		}
	}
	if text.String() != "Hello" {
		t.Fatalf("text = %q", text.String())
	}
	if len(toolCalls) != 1 || toolCalls[0].ID != "call_1" || toolCalls[0].Name != "read" || string(toolCalls[0].Input) != `{"path":"a.txt"}` {
		t.Fatalf("tool calls = %+v", toolCalls)
	}
	if finish != provider.FinishToolCalls {
		t.Fatalf("finish = %q", finish)
	}
	if usage.InputTokens != 10 || usage.OutputTokens != 5 || usage.TotalTokens != 15 {
		t.Fatalf("usage = %+v", usage)
	}
	if resp.ID != "resp_1" || resp.Model != "claude-opus-5-5" {
		t.Fatalf("response = %+v", resp)
	}
	if gotURL != "/v1/messages" || gotAuth != "Bearer test-key" || gotCustom != "1" {
		t.Fatalf("request url=%q auth=%q custom=%q", gotURL, gotAuth, gotCustom)
	}
	if gotBody["model"] != "auto" {
		t.Fatalf("model = %v", gotBody["model"])
	}
	ctx, _ := gotBody["context"].(map[string]any)
	msgs, _ := ctx["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("context.messages = %v", ctx)
	}
	first, _ := msgs[0].(map[string]any)
	if first["role"] != "user" || first["content"] != "Hello" {
		t.Fatalf("user message = %v", first)
	}
	opts, _ := gotBody["options"].(map[string]any)
	if opts["maxTokens"] != float64(100) || opts["toolChoice"] != "auto" || opts["temperature"] != 0.5 {
		t.Fatalf("options = %v", opts)
	}
}

func TestPiMessagesRequestMapsSystemToolsAndToolResult(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"done\",\"reason\":\"stop\",\"usage\":{\"input\":1,\"output\":1,\"cacheRead\":0,\"cacheWrite\":0,\"totalTokens\":2}}\n\n")
	}))
	defer srv.Close()

	m := Chat("auto", WithAPIKey("k"), WithBaseURL(srv.URL))
	_, err := m.DoGenerate(context.Background(), provider.GenerateParams{
		System: "Be brief.",
		Tools:  []provider.ToolDefinition{{Name: "read", Description: "Read a file", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)}},
		Messages: []provider.Message{
			{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "Hi"}}},
			{Role: provider.RoleAssistant, Content: []provider.Part{
				{Type: provider.PartText, Text: "Reading."},
				{Type: provider.PartToolCall, ToolCallID: "call_1", ToolName: "read", ToolInput: json.RawMessage(`{"path":"a.txt"}`)},
			}},
			{Role: provider.RoleTool, Content: []provider.Part{{Type: provider.PartToolResult, ToolCallID: "call_1", ToolOutput: "contents"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, _ := gotBody["context"].(map[string]any)
	msgs, _ := ctx["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("messages = %d: %v", len(msgs), msgs)
	}
	sys, _ := msgs[0].(map[string]any)
	if sys["role"] != "system" || sys["content"] != "Be brief." {
		t.Fatalf("system = %v", sys)
	}
	tools, _ := sys["toolsAdded"].([]any)
	if len(tools) != 1 {
		t.Fatalf("toolsAdded = %v", sys["toolsAdded"])
	}
	tool0, _ := tools[0].(map[string]any)
	if tool0["name"] != "read" || tool0["description"] != "Read a file" {
		t.Fatalf("tool = %v", tool0)
	}
	asst, _ := msgs[2].(map[string]any)
	blocks, _ := asst["content"].([]any)
	if asst["role"] != "assistant" || len(blocks) != 2 {
		t.Fatalf("assistant = %v", asst)
	}
	tc, _ := blocks[1].(map[string]any)
	if tc["type"] != "toolCall" || tc["id"] != "call_1" || tc["name"] != "read" {
		t.Fatalf("toolCall block = %v", tc)
	}
	if args, _ := tc["arguments"].(map[string]any); args["path"] != "a.txt" {
		t.Fatalf("toolCall arguments = %v", tc["arguments"])
	}
	tr, _ := msgs[3].(map[string]any)
	if tr["role"] != "toolResult" || tr["toolCallId"] != "call_1" || tr["toolName"] != "read" {
		t.Fatalf("toolResult = %v", tr)
	}
}

func TestPiMessagesStreamWithoutTerminalEventIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"start\"}\n\n")
	}))
	defer srv.Close()
	m := Chat("auto", WithAPIKey("k"), WithBaseURL(srv.URL))
	sr, err := m.DoStream(context.Background(), provider.GenerateParams{
		Messages: []provider.Message{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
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
	if gotErr == nil || !strings.Contains(gotErr.Error(), "without a terminal event") {
		t.Fatalf("error = %v", gotErr)
	}
}

func TestPiMessagesHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key","code":"unauthorized"}}`)
	}))
	defer srv.Close()
	m := Chat("auto", WithAPIKey("k"), WithBaseURL(srv.URL))
	_, err := m.DoStream(context.Background(), provider.GenerateParams{
		Messages: []provider.Message{{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}}},
	})
	if err == nil || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("error = %v", err)
	}
}
