package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
)

// openAISSEChunk builds one OpenAI chat-completions streaming chunk (0901).
func openAISSEChunk(delta string, finish any) string {
	body := map[string]any{
		"id": "c1", "object": "chat.completion.chunk", "created": 1, "model": "gpt-4o",
		"choices": []any{map[string]any{
			"index": 0, "delta": json.RawMessage(delta), "finish_reason": finish,
		}},
	}
	b, _ := json.Marshal(body)
	return "data: " + string(b) + "\n\n"
}

func sseOpenAIText(text string) string {
	delta, _ := json.Marshal(map[string]any{"content": text})
	return openAISSEChunk(string(delta), nil) + openAISSEChunk(`{}`, "stop") + "data: [DONE]\n\n"
}

func sseOpenAIReasoningThenText(reasoning, text string) string {
	r, _ := json.Marshal(map[string]any{"reasoning_content": reasoning})
	delta, _ := json.Marshal(map[string]any{"content": text})
	return openAISSEChunk(string(r), nil) + openAISSEChunk(string(delta), nil) +
		openAISSEChunk(`{}`, "stop") + "data: [DONE]\n\n"
}

func sseOpenAIToolCall(id, name, args string) string {
	mid := len(args) / 2
	head, tail := args[:mid], args[mid:]
	d1, _ := json.Marshal(map[string]any{"tool_calls": []any{map[string]any{
		"index": 0, "id": id, "type": "function",
		"function": map[string]any{"name": name, "arguments": head},
	}}})
	d2, _ := json.Marshal(map[string]any{"tool_calls": []any{map[string]any{
		"index": 0, "function": map[string]any{"arguments": tail},
	}}})
	return openAISSEChunk(string(d1), nil) + openAISSEChunk(string(d2), nil) +
		openAISSEChunk(`{}`, "tool_calls") + "data: [DONE]\n\n"
}

func writeSSE(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, body)
}

func newFakeSSE(handler func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Zero-config gateway discovery (0861) probes GET .../models before the
		// first chat turn; answer it without invoking scripted handlers.
		if r.Method == http.MethodGet && (r.URL.Path == "/models" || r.URL.Path == "/v1/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"object":"list","data":[]}`)
			return
		}
		handler(w, r)
	}))
}
