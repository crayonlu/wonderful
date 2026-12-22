package wfprovider_test

import (
	"context"
	"testing"
	"time"

	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// BF-0103-RETRY/BF-D4.1: the typed policy honors Retry-After and the recorded
// latency distribution is stable enough to assert a budget.
func TestRetryHonorsRetryAfterBudget(t *testing.T) {
	rl := `{"error":{"message":"slow down","type":"rate_limit_exceeded_error"}}`
	p := wftestkit.StartFakeProvider(t,
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After": "1"}, Body: &rl},
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After": "1"}, Body: &rl},
		wftestkit.TextStep(wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})),
	)
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	wfprovider.RegisterModel("retry-test",
		openai.Chat("retry-test", openai.WithAPIKey("k"), openai.WithBaseURL(p.BaseURL())),
		message.WireOpenAIChatCompletions)

	prov := wfprovider.New().(wfcore.Provider)
	start := time.Now()
	stream, err := prov.Stream(context.Background(), &wfcore.Request{
		Model: "retry-test", MaxRetries: 3,
		Messages: []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "hi"}},
		}},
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
	elapsed := time.Since(start)
	if p.Hits() != 3 {
		t.Fatalf("attempts = %d, want 3", p.Hits())
	}
	if elapsed < 1800*time.Millisecond {
		t.Fatalf("retry returned too early: %s (Retry-After not honored)", elapsed)
	}
	if elapsed > 6*time.Second {
		t.Fatalf("retry exceeded the budget: %s", elapsed)
	}
}
