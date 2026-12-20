package wfmessage_test

// Live integration tests: these hit the real qiniu/conatus-free endpoint.
// They are skipped unless WF_LIVE_BASE_URL / WF_LIVE_API_KEY / WF_LIVE_MODEL are set.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

func liveEnv(t *testing.T) (base, key, alt, model string) {
	t.Helper()
	base = os.Getenv("WF_LIVE_BASE_URL")
	key = os.Getenv("WF_LIVE_API_KEY")
	alt = os.Getenv("WF_LIVE_ALT_API_KEY")
	model = os.Getenv("WF_LIVE_MODEL")
	if base == "" || key == "" || model == "" {
		t.Skip("WF_LIVE_BASE_URL / WF_LIVE_API_KEY / WF_LIVE_MODEL not set; skipping live test")
	}
	return
}

func liveMessages(t *testing.T) (message.SystemPrompt, message.Projection) {
	t.Helper()
	sys := message.NewSystemPrompt([]byte("You are a terse assistant. Follow the instruction exactly."))
	b := message.NewTurnBuilder(1)
	_ = b.Add(message.ItemUser{
		ID: "u1", Gen: 1,
		Content: []message.Content{{Type: "text", Text: "Say exactly: pong"}},
	})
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

func newLiveModel(base, key, model string) provider.LanguageModel {
	return openai.Chat(model, openai.WithAPIKey(key), openai.WithBaseURL(base))
}

func TestLiveQiniuConatusFree_RequestMatchesProject(t *testing.T) {
	base, key, alt, model := liveEnv(t)
	if err := runLiveRequestTest(t, base, key, model); err != nil && alt != "" {
		t.Logf("primary key failed, retrying with alternate: %v", err)
		if err := runLiveRequestTest(t, base, alt, model); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

func runLiveRequestTest(t *testing.T, base, key, model string) error {
	t.Helper()
	sys, proj := liveMessages(t)
	wire, err := message.ToGoAIMessages(proj.Messages())
	if err != nil {
		return err
	}
	var captured []provider.Message
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	lm := newLiveModel(base, key, model)
	res, err := goai.GenerateText(ctx, lm,
		goai.WithSystem(string(sys.Bytes())),
		goai.WithMessages(wire...),
		goai.WithProviderOptions(map[string]any{"useResponsesAPI": false}),
		goai.WithMaxOutputTokens(128),
		goai.WithTimeout(90*time.Second),
		goai.WithMaxRetries(8),
		goai.WithOnRequest(func(info goai.RequestInfo) { captured = info.Messages }),
	)
	if err != nil {
		return err
	}
	if res == nil {
		t.Fatal("nil result")
	}
	// OnRequest captures the exact provider.Message conversation; the non-system
	// suffix must be exactly the canonical Project() output mapped to the wire.
	if len(captured) < 2 {
		t.Fatalf("captured %d request messages, want system+user", len(captured))
	}
	if captured[0].Role != provider.RoleSystem {
		t.Fatalf("first captured role = %s, want system", captured[0].Role)
	}
	user := captured[len(captured)-1]
	if user.Role != provider.RoleUser || len(user.Content) != 1 || user.Content[0].Text != "Say exactly: pong" {
		t.Fatalf("provider saw wrong user message: %+v", user)
	}
	if res.TotalUsage.TotalTokens == 0 {
		t.Fatalf("live response reported no usage: %+v", res.TotalUsage)
	}
	t.Logf("live ok model=%s finish=%s tokens=%d text=%q reasoning=%q", model, res.FinishReason, res.TotalUsage.TotalTokens, truncate(res.Text, 80), truncate(res.Reasoning, 80))
	return nil
}

func TestLiveQiniuConatusFree_Stream(t *testing.T) {
	base, key, alt, model := liveEnv(t)
	if err := runLiveStreamTest(t, base, key, model); err != nil && alt != "" {
		t.Logf("primary key failed, retrying with alternate: %v", err)
		if err := runLiveStreamTest(t, base, alt, model); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

func runLiveStreamTest(t *testing.T, base, key, model string) error {
	t.Helper()
	sys, proj := liveMessages(t)
	wire, err := message.ToGoAIMessages(proj.Messages())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	lm := newLiveModel(base, key, model)
	stream, err := goai.StreamText(ctx, lm,
		goai.WithSystem(string(sys.Bytes())),
		goai.WithMessages(wire...),
		goai.WithProviderOptions(map[string]any{"useResponsesAPI": false}),
		goai.WithMaxOutputTokens(128),
		goai.WithTimeout(90*time.Second),
		goai.WithMaxRetries(8),
	)
	if err != nil {
		return err
	}
	var chunks int
	for range stream.TextStream() {
		chunks++
	}
	if err := stream.Err(); err != nil {
		return err
	}
	if chunks == 0 {
		t.Fatal("stream produced no chunks")
	}
	t.Logf("live stream ok model=%s chunks=%d text=%q", model, chunks, truncate(stream.Result().Text, 80))
	return nil
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
