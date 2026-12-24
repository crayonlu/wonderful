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

const anthropicSSE = `event: message_start
data: {"type":"message_start","message":{"id":"m1","model":"claude-test","usage":{"input_tokens":11,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}

event: message_stop
data: {"type":"message_stop"}

`

// countCacheControl walks the serialized request and counts cache_control
// markers, which is what Anthropic treats as cache breakpoints.
func countCacheControl(v any) int {
	switch t := v.(type) {
	case map[string]any:
		n := 0
		for k, child := range t {
			if k == "cache_control" {
				n++
			}
			n += countCacheControl(child)
		}
		return n
	case []any:
		n := 0
		for _, child := range t {
			n += countCacheControl(child)
		}
		return n
	}
	return 0
}

// TestAnthropicCacheBreakpointsEmitted proves the conversation prefix is marked
// cacheable. Without it every turn re-bills the whole history on Anthropic.
func TestAnthropicCacheBreakpointsEmitted(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &captured)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = io.WriteString(w, anthropicSSE)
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
	store := mapStore{m: map[wfcore.CredentialRef]string{"ant/key": "k"}}
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatal(err)
	}
	p := wfprovider.New().(wfcore.Provider)
	msgs := []message.Message{
		message.ItemUser{ID: "u1", Content: []message.Content{{Type: "text", Text: "first"}}},
		message.ItemAssistant{Content: []message.AssistantBlock{{Type: "text", Text: "a1"}}},
		message.ItemUser{ID: "u2", Content: []message.Content{{Type: "text", Text: "second"}}},
		message.ItemAssistant{Content: []message.AssistantBlock{{Type: "text", Text: "a2"}}},
		message.ItemUser{ID: "u3", Content: []message.Content{{Type: "text", Text: "third"}}},
	}
	st, err := p.Stream(context.Background(), &wfcore.Request{
		Model: "claude-test", WireFormat: message.WireAnthropicMessages, Messages: msgs,
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, ok, err := st.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	if n := countCacheControl(captured); n != 2 {
		b, _ := json.MarshalIndent(captured, "", "  ")
		t.Fatalf("cache_control markers = %d, want 2\n%s", n, b)
	}
}

// A gateway that rejects cache_control can turn it off, and then no marker is
// emitted at all.
func TestAnthropicCacheBreakpointsCanBeDisabled(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &captured)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = io.WriteString(w, anthropicSSE)
	}))
	defer srv.Close()

	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	cfg := &wfprovider.ProviderConfig{Providers: map[string]wfprovider.ProviderSpec{
		"ant": {
			Name: "ant", Kind: "anthropic", BaseURL: srv.URL,
			Wire: message.WireAnthropicMessages, Model: "claude-nocache",
			Credential: "ant/key",
			Options:    map[string]any{"prompt_cache": "off"},
		},
	}}
	store := mapStore{m: map[wfcore.CredentialRef]string{"ant/key": "k"}}
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatal(err)
	}
	p := wfprovider.New().(wfcore.Provider)
	msgs := []message.Message{
		message.ItemUser{ID: "u1", Content: []message.Content{{Type: "text", Text: "first"}}},
		message.ItemUser{ID: "u2", Content: []message.Content{{Type: "text", Text: "second"}}},
	}
	st, err := p.Stream(context.Background(), &wfcore.Request{
		Model: "claude-nocache", WireFormat: message.WireAnthropicMessages, Messages: msgs,
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, ok, err := st.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	if n := countCacheControl(captured); n != 0 {
		t.Fatalf("cache_control markers = %d, want 0", n)
	}
}
