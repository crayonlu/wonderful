package wfprovider_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// BF-0201-COUNTTOKENS-LIVE: verify the real Anthropic count_tokens HTTP path
// through a local gateway that translates Anthropic Messages / count_tokens to
// the live qiniu OpenAI-compatible endpoint. No Anthropic key is required.
//
// Skipped unless WF_LIVE_BASE_URL / WF_LIVE_API_KEY / WF_LIVE_MODEL are set
// (same live-env convention as TestLiveProviderQiniuConatusFree).
func TestLiveCountTokensViaAnthropicGateway(t *testing.T) {
	base, key, model := os.Getenv("WF_LIVE_BASE_URL"), os.Getenv("WF_LIVE_API_KEY"), os.Getenv("WF_LIVE_MODEL")
	if base == "" || key == "" || model == "" {
		t.Skip("live env not set; skipping Anthropic gateway count_tokens live test")
	}
	gw := wftestkit.StartAnthropicGateway(t, base, key)
	defer gw.Close()

	t.Setenv("WF_LIVE_GATEWAY_KEY", "gateway-key")
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	cfg := &wfprovider.ProviderConfig{Providers: map[string]wfprovider.ProviderSpec{
		"gw": {
			Name: "gw", Kind: "anthropic", Model: model, BaseURL: gw.URL,
			Wire: message.WireAnthropicMessages, APIKeyEnv: "WF_LIVE_GATEWAY_KEY",
		},
	}}
	if err := wfprovider.Configure(context.Background(), cfg, envFallbackStore{}); err != nil {
		t.Fatalf("configure gateway: %v", err)
	}
	sys, proj := messageFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// 1) Real Anthropic-wire generation through the gateway.
	stream, err := providerStream().Stream(ctx, &wfcore.Request{
		Model: model, WireFormat: message.WireAnthropicMessages,
		System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 0,
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	var text strings.Builder
	var usage *wfcore.Usage
	for {
		d, ok, err := stream.Next()
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if !ok {
			break
		}
		text.WriteString(d.Text)
		if d.Usage != nil {
			usage = d.Usage
		}
	}
	if text.String() == "" || usage == nil || usage.InputTokens == 0 {
		t.Fatalf("live gateway stream: text=%q usage=%+v", text.String(), usage)
	}

	// 2) Real Anthropic POST /v1/messages/count_tokens on the exact same prompt.
	ctr, ok := providerStream().(wfcore.TokenCounter)
	if !ok {
		t.Fatal("provider.goai does not implement wfcore.TokenCounter")
	}
	count, err := ctr.CountTokens(ctx, model, sys.Bytes(), proj.Messages())
	if err != nil {
		t.Fatalf("count_tokens: %v", err)
	}
	if count == 0 {
		t.Fatal("count_tokens returned zero")
	}
	// Same order of magnitude as the generation's prompt usage (qiniu reports
	// prompt_tokens for both paths, so they match closely; allow 2x drift for
	// gateway framing differences).
	ratio := float64(count) / float64(usage.InputTokens)
	if ratio < 0.5 || ratio > 2.0 {
		t.Fatalf("count_tokens=%d and prompt usage=%d are not the same order (ratio %.2f)",
			count, usage.InputTokens, ratio)
	}
	t.Logf("Anthropic gateway count_tokens ok: count=%d prompt_usage=%d ratio=%.2f text=%q",
		count, usage.InputTokens, ratio, trunc(text.String(), 60))
}

// envFallbackStore resolves env:NAME refs using the live-test env var.
type envFallbackStore struct{}

func (envFallbackStore) Resolve(_ context.Context, ref wfcore.CredentialRef) (*wfcore.SecretHandle, error) {
	name := strings.TrimPrefix(string(ref), "env:")
	if name != string(ref) {
		if v := os.Getenv(name); v != "" {
			return wfcore.NewSecretHandle(ref, v), nil
		}
	}
	return nil, &wfcore.WFError{Code: wfcore.WF6300, Op: "credential_not_found", Msg: "missing " + string(ref)}
}
func (envFallbackStore) Refresh(context.Context) error { return nil }
