package wfprovider_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func TestAnthropicCountTokens(t *testing.T) {
	var path, key, version string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, key, version = r.URL.Path, r.Header.Get("x-api-key"), r.Header.Get("anthropic-version")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"input_tokens":321}`))
	}))
	defer srv.Close()

	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	cfg := &wfprovider.ProviderConfig{Providers: map[string]wfprovider.ProviderSpec{
		"ant": {
			Name: "ant", Kind: "anthropic", BaseURL: srv.URL,
			Wire: message.WireAnthropicMessages, Model: "claude-test",
			Credential: "ant/key",
		},
	}}
	store := mapStore{m: map[wfcore.CredentialRef]string{"ant/key": "secret-key"}}
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatal(err)
	}

	p := wfprovider.New().(wfcore.TokenCounter)
	msgs := []message.Message{
		message.ItemUser{ID: "u", Content: []message.Content{{Type: "text", Text: "hello"}}},
		message.ItemAssistant{Content: []message.AssistantBlock{{Type: "text", Text: "hi"}}},
		message.ItemToolCall{ID: "t1", Name: "fs_read", Arguments: json.RawMessage(`{"path":"a.txt"}`)},
		message.ItemToolResult{ID: "t1", Content: []message.Content{{Type: "text", Text: "body"}}},
	}
	n, err := p.CountTokens(context.Background(), "claude-test", []byte("system prompt"), msgs)
	if err != nil {
		t.Fatal(err)
	}
	if n != 321 {
		t.Fatalf("count = %d, want 321", n)
	}
	if path != "/v1/messages/count_tokens" {
		t.Fatalf("path = %s", path)
	}
	if key != "secret-key" || version != "2023-06-01" {
		t.Fatalf("headers: key=%q version=%q", key, version)
	}
	if body["model"] != "claude-test" || body["system"] != "system prompt" {
		t.Fatalf("body = %v", body)
	}
	entries, _ := body["messages"].([]any)
	if len(entries) != 4 {
		t.Fatalf("messages = %d, want 4 (%v)", len(entries), body["messages"])
	}
	first, _ := entries[0].(map[string]any)
	content, _ := first["content"].([]any)
	block, _ := content[0].(map[string]any)
	if block["type"] != "text" || block["text"] != "hello" {
		t.Fatalf("first block = %v", block)
	}
}

func TestCountTokensUnsupportedModelIsWF2006(t *testing.T) {
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	wfprovider.RegisterModel("openai-test", nil, message.WireOpenAIChatCompletions)

	p := wfprovider.New().(wfcore.TokenCounter)
	_, err := p.CountTokens(context.Background(), "openai-test", nil, nil)
	if wfcore.CodeOf(err) != wfcore.WF2006 {
		t.Fatalf("err = %v, want WF2006", err)
	}
}
