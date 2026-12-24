package wfprovider_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func resetAndRegister(t *testing.T, modelID, baseURL, apiKey string) {
	t.Helper()
	wfprovider.ResetModelsForTest()
	wfprovider.RegisterModel(modelID, openai.Chat(modelID, openai.WithAPIKey(apiKey), openai.WithBaseURL(baseURL)), message.WireOpenAIChatCompletions)
}

func sseChat(text string, finish string, usage *provider.Usage) string {
	var b strings.Builder
	if text != "" {
		fmt.Fprintf(&b, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":null}]}\n\n", text)
	}
	if finish != "" || usage != nil {
		usageJSON := "null"
		if usage != nil {
			usageJSON = fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}`,
				usage.InputTokens, usage.OutputTokens, usage.TotalTokens)
		}
		fmt.Fprintf(&b, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}],\"usage\":%s}\n\n", finish, usageJSON)
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func TestStreamCanonicalRequestEqualsProject(t *testing.T) {
	var mu sync.Mutex
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		body = string(b)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseChat("pong", "stop", &provider.Usage{InputTokens: 5, OutputTokens: 1, TotalTokens: 6}))
	}))
	defer srv.Close()

	resetAndRegister(t, "m", srv.URL, "test")
	sys, proj := messageFixture(t)

	req := &wfcore.Request{
		Model: "m", WireFormat: message.WireOpenAIChatCompletions,
		System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 0, MaxOutputTokens: 32,
	}
	stream, err := providerStream().Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	var finish message.StopReason
	var usage *wfcore.Usage
	for {
		d, ok, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		text.WriteString(d.Text)
		if d.Reasoning != "" {
			text.WriteString(d.Reasoning)
		}
		if d.FinishReason != "" {
			finish = d.FinishReason
		}
		if d.Usage != nil {
			usage = d.Usage
		}
	}
	if text.String() != "pong" {
		t.Fatalf("text = %q, want pong", text.String())
	}
	if finish != message.StopEndTurn {
		t.Fatalf("finish = %s, want end_turn", finish)
	}
	if usage == nil || usage.TotalTokens != 6 {
		t.Fatalf("usage = %+v, want total 6", usage)
	}
	mu.Lock()
	got := body
	mu.Unlock()
	if !strings.Contains(got, `"Say exactly: pong"`) || !strings.Contains(got, `"role":"user"`) {
		t.Fatalf("provider did not receive canonical user message: %s", got)
	}
}

func TestQuotaErrorIsWF2001(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"message":"Too many requests for this free model (quota)","type":"rate_limit_exceeded_error"}}`)
	}))
	defer srv.Close()
	resetAndRegister(t, "m", srv.URL, "test")
	sys, proj := messageFixture(t)
	_, err := providerStream().Stream(context.Background(), &wfcore.Request{Model: "m", System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 0})
	if wfcore.CodeOf(err) != wfcore.WF2001 {
		t.Fatalf("want WF2001, got %v", err)
	}
}

func TestRetryExhaustedIsWF2002(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":{"message":"internal error"}}`)
	}))
	defer srv.Close()
	resetAndRegister(t, "m", srv.URL, "test")
	sys, proj := messageFixture(t)
	_, err := providerStream().Stream(context.Background(), &wfcore.Request{Model: "m", System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 1})
	if wfcore.CodeOf(err) != wfcore.WF2002 {
		t.Fatalf("want WF2002, got %v", err)
	}
}

func TestUnknownWireAndModel(t *testing.T) {
	_, err := providerStream().Stream(context.Background(), &wfcore.Request{Model: "m", WireFormat: "bogus"})
	if wfcore.CodeOf(err) != wfcore.WF2006 {
		t.Fatalf("want WF2006 for unknown wire, got %v", err)
	}
	_, err = providerStream().Stream(context.Background(), &wfcore.Request{Model: "no/such-model"})
	if wfcore.CodeOf(err) != wfcore.WF2006 {
		t.Fatalf("want WF2006 for unknown model, got %v", err)
	}
}

func TestCatalogSnapshot(t *testing.T) {
	snap := wfprovider.CatalogSnapshot()
	if snap.Date != "2026-12-21" || len(snap.Models) == 0 {
		t.Fatalf("bad catalog: %+v", snap)
	}
	if snap.Models[0].ID != "qiniu/conatus-free" {
		t.Fatalf("catalog[0] = %+v", snap.Models[0])
	}
}

func TestProviderPluginRegistered(t *testing.T) {
	var found bool
	for _, m := range wfcore.RegisteredMeta() {
		if m.ID == wfprovider.PluginID {
			found = true
			if m.Kind != wfcore.KindProvider {
				t.Fatalf("kind = %s, want provider", m.Kind)
			}
		}
	}
	if !found {
		t.Fatal("provider.goai not in compiled registry")
	}
}

func messageFixture(t *testing.T) (message.SystemPrompt, message.Projection) {
	t.Helper()
	sys := message.NewSystemPrompt([]byte("You are terse."))
	b := message.NewTurnBuilder(1)
	_ = b.Add(message.ItemUser{ID: "u1", Gen: 1, Content: []message.Content{{Type: "text", Text: "Say exactly: pong"}}})
	turn, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	proj, err := message.Project([]message.SessionEvent{{Kind: "turn", Turn: turn}})
	if err != nil {
		t.Fatal(err)
	}
	return sys, proj
}

var _ = time.Second

func providerStream() wfcore.Provider { return wfprovider.New().(wfcore.Provider) }

func TestRetiredModelIsWF2005(t *testing.T) {
	when := "2026-01-01"
	wfprovider.SetCatalogForTest([]wfprovider.ModelSpec{{ID: "old/model", Wire: message.WireOpenAIChatCompletions, RetiredAt: &when}})
	defer wfprovider.ResetCatalogForTest()
	_, err := providerStream().Stream(context.Background(), &wfcore.Request{Model: "old/model"})
	if wfcore.CodeOf(err) != wfcore.WF2005 {
		t.Fatalf("want WF2005, got %v", err)
	}
}

func TestWireMustMatchModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseChat("ok", "stop", nil))
	}))
	defer srv.Close()
	resetAndRegister(t, "m", srv.URL, "test")
	sys, proj := messageFixture(t)
	_, err := providerStream().Stream(context.Background(), &wfcore.Request{
		Model: "m", WireFormat: message.WireAnthropicMessages, System: sys.Bytes(), Messages: proj.Messages(),
	})
	if wfcore.CodeOf(err) != wfcore.WF2006 {
		t.Fatalf("want WF2006 for wire mismatch, got %v", err)
	}
}

func TestAllWireFormatsSupported(t *testing.T) {
	if len(message.AllWireFormats()) < 13 {
		t.Fatalf("wire count = %d", len(message.AllWireFormats()))
	}
	for _, w := range message.AllWireFormats() {
		if !wfprovider.WireSupported(w) {
			t.Fatalf("provider.goai rejects known wire %q", w)
		}
	}
	if wfprovider.WireSupported("bogus") {
		t.Fatal("provider.goai accepted unknown wire")
	}
}

func TestNormalizeUsage(t *testing.T) {
	// No cache: plain passthrough.
	plain := wfprovider.NormalizeUsage(provider.Usage{InputTokens: 100, OutputTokens: 20, TotalTokens: 120, ReasoningTokens: 4})
	if plain.InputTokens != 100 || plain.OutputTokens != 20 || plain.TotalTokens != 120 || plain.ReasoningTokens != 4 {
		t.Fatalf("plain usage mapping wrong: %+v", plain)
	}
	// OpenAI convention: prompt_tokens already includes the cached part.
	inclusive := wfprovider.NormalizeUsage(provider.Usage{InputTokens: 100, OutputTokens: 20, TotalTokens: 120, CacheReadTokens: 60})
	if inclusive.InputTokens != 100 || inclusive.CacheReadTokens != 60 || inclusive.TotalTokens != 120 {
		t.Fatalf("inclusive usage mapping wrong: %+v", inclusive)
	}
	// qiniu-style disjoint: prompt excludes cache and total adds it back.
	disjoint := wfprovider.NormalizeUsage(provider.Usage{InputTokens: 40, OutputTokens: 20, TotalTokens: 120, CacheReadTokens: 60})
	if disjoint.InputTokens != 100 || disjoint.CacheReadTokens != 60 || disjoint.TotalTokens != 120 {
		t.Fatalf("disjoint usage mapping wrong: %+v", disjoint)
	}
}

func TestRetryThenSuccess(t *testing.T) {
	var attempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"message":"transient"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseChat("ok", "stop", nil))
	}))
	defer srv.Close()
	resetAndRegister(t, "m", srv.URL, "test")
	sys, proj := messageFixture(t)
	stream, err := providerStream().Stream(context.Background(), &wfcore.Request{
		Model: "m", System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, ok, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
}
