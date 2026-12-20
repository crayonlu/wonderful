package wfprovider_test

// Live provider test: skipped unless WF_LIVE_BASE_URL / WF_LIVE_API_KEY /
// WF_LIVE_MODEL are set. It uses only qiniu/conatus-free through provider.goai.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func liveEnv(t *testing.T) (base, key, alt, model string) {
	t.Helper()
	base = os.Getenv("WF_LIVE_BASE_URL")
	key = os.Getenv("WF_LIVE_API_KEY")
	alt = os.Getenv("WF_LIVE_ALT_API_KEY")
	model = os.Getenv("WF_LIVE_MODEL")
	if base == "" || key == "" || model == "" {
		t.Skip("live env not set; skipping provider live test")
	}
	return
}

func TestLiveProviderQiniuConatusFree(t *testing.T) {
	base, key, alt, model := liveEnv(t)
	if err := runLiveProvider(t, base, key, model); err != nil && alt != "" {
		t.Logf("primary key failed, retrying alternate: %v", err)
		if err := runLiveProvider(t, base, alt, model); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

func runLiveProvider(t *testing.T, base, key, model string) error {
	t.Helper()
	wfprovider.ResetModelsForTest()
	wfprovider.RegisterModel(model, openai.Chat(model, openai.WithAPIKey(key), openai.WithBaseURL(base)), message.WireOpenAIChatCompletions)
	sys, proj := messageFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	stream, err := providerStream().Stream(ctx, &wfcore.Request{
		Model: model, WireFormat: message.WireOpenAIChatCompletions,
		System: sys.Bytes(), Messages: proj.Messages(),
		MaxRetries: 8, MaxOutputTokens: 128,
	})
	if err != nil {
		return err
	}
	var text, reasoning string
	var finish message.StopReason
	var usage *wfcore.Usage
	for {
		d, ok, err := stream.Next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		text += d.Text
		reasoning += d.Reasoning
		if d.FinishReason != "" {
			finish = d.FinishReason
		}
		if d.Usage != nil {
			usage = d.Usage
		}
	}
	if text == "" && reasoning == "" {
		t.Fatal("live provider produced no text or reasoning")
	}
	if usage == nil || usage.TotalTokens == 0 {
		t.Fatalf("live provider produced no usage: %+v", usage)
	}
	t.Logf("provider live ok model=%s finish=%s tokens=%d text=%q", model, finish, usage.TotalTokens, trunc(text, 80))
	return nil
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
