package wftokens_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/anthropic"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// AC-1: the same real prompt (1100 tokens, 800 of them cached) normalizes to
// one TokenUsage across OpenAI, Anthropic and Google wires. Anthropic reports
// cached tokens outside input_tokens, so they must be added.
func TestUsageMapsAcrossWires(t *testing.T) {
	openai := wfprovider.NormalizeUsageForWire(provider.Usage{
		InputTokens: 1100, OutputTokens: 50, TotalTokens: 1150, CacheReadTokens: 800,
	}, message.WireOpenAIChatCompletions)
	anthropicU := wfprovider.NormalizeUsageForWire(provider.Usage{
		InputTokens: 200, OutputTokens: 50, CacheReadTokens: 800, CacheWriteTokens: 100,
	}, message.WireAnthropicMessages)
	google := wfprovider.NormalizeUsageForWire(provider.Usage{
		InputTokens: 1100, OutputTokens: 50, TotalTokens: 1150, CacheReadTokens: 800,
	}, message.WireGoogleGenerativeAI)

	// qiniu reports prompt_tokens as the uncached part and cache on top:
	// total = prompt + cache + output. The inclusive-convention heuristic must
	// still produce the full prompt and never let cache exceed it.
	qiniu := wfprovider.NormalizeUsageForWire(provider.Usage{
		InputTokens: 40, OutputTokens: 10, TotalTokens: 110, CacheReadTokens: 60,
	}, message.WireOpenAIChatCompletions)
	if qiniu.InputTokens != 100 || qiniu.CacheReadTokens != 60 || qiniu.TotalTokens != 110 {
		t.Errorf("qiniu disjoint usage = %+v, want prompt 100 cache 60 total 110", qiniu)
	}
	if qiniu.CacheReadTokens > qiniu.InputTokens {
		t.Errorf("qiniu: cache_read exceeds prompt")
	}

	for name, u := range map[string]wfcore.Usage{"openai": openai, "anthropic": anthropicU, "google": google} {
		if u.InputTokens != 1100 {
			t.Errorf("%s: prompt = %d, want 1100 (full prompt including cache)", name, u.InputTokens)
		}
		if u.CacheReadTokens != 800 {
			t.Errorf("%s: cache_read = %d, want 800", name, u.CacheReadTokens)
		}
		if u.CacheReadTokens > u.InputTokens {
			t.Errorf("%s: cache_read exceeds prompt", name)
		}
		if u.OutputTokens != 50 {
			t.Errorf("%s: output = %d", name, u.OutputTokens)
		}
		if u.TotalTokens != 1150 {
			t.Errorf("%s: total = %d, want 1150", name, u.TotalTokens)
		}
	}
}

// AC-1 end to end: an Anthropic SSE stream with cache counters reaches the
// canonical Usage with a full prompt.
func TestAnthropicSSECacheReachesCanonicalUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, wftestkit.SSEAnthropicText("pong", &wftestkit.Usage{
			Input: 200, Output: 50, CacheRead: 800, CacheWrite: 100,
		}))
	}))
	defer srv.Close()

	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	wfprovider.RegisterModel("claude-test",
		anthropic.Chat("claude-test", anthropic.WithAPIKey("k"), anthropic.WithBaseURL(srv.URL)),
		message.WireAnthropicMessages)

	p := wfprovider.New().(wfcore.Provider)
	stream, err := p.Stream(context.Background(), &wfcore.Request{
		Model:      "claude-test",
		WireFormat: message.WireAnthropicMessages,
		Messages: []message.Message{message.ItemUser{
			ID: "u", Content: []message.Content{{Type: "text", Text: "ping"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var usage wfcore.Usage
	for {
		d, ok, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if d.Usage != nil {
			usage = *d.Usage
		}
	}
	if usage.InputTokens != 1100 || usage.CacheReadTokens != 800 || usage.CacheWriteTokens != 100 {
		t.Fatalf("usage = %+v, want prompt 1100 with cache 800/100", usage)
	}
}
