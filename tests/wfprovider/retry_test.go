package wfprovider_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func registerRetryModel(t *testing.T, id, base string) {
	t.Helper()
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	wfprovider.RegisterModel(id,
		openai.Chat(id, openai.WithAPIKey("k"), openai.WithBaseURL(base)),
		message.WireOpenAIChatCompletions)
}

func drain(t *testing.T, stream wfcore.Stream) {
	t.Helper()
	for {
		_, ok, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return
		}
	}
}

func userReq(model string, retries int) *wfcore.Request {
	return &wfcore.Request{
		Model: model, MaxRetries: retries,
		Messages: []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "hi"}},
		}},
	}
}

func recordBackoff(t *testing.T) *[]time.Duration {
	t.Helper()
	var mu sync.Mutex
	waits := []time.Duration{}
	restore := wfprovider.SetBackoffForTest(func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		return ctx.Err()
	})
	t.Cleanup(restore)
	return &waits
}

// BF-0103-RETRY/BF-D4.1: the typed policy honors Retry-After. Sleep is
// injected so the assertion does not wait in real time.
func TestRetryHonorsRetryAfterBudget(t *testing.T) {
	waits := recordBackoff(t)
	rl := `{"error":{"message":"slow down","type":"rate_limit_exceeded_error"}}`
	p := wftestkit.StartFakeProvider(t,
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After": "1"}, Body: &rl},
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After": "1"}, Body: &rl},
		wftestkit.TextStep(wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})),
	)
	registerRetryModel(t, "retry-test", p.BaseURL())

	prov := wfprovider.New().(wfcore.Provider)
	stream, err := prov.Stream(context.Background(), userReq("retry-test", 3))
	if err != nil {
		t.Fatal(err)
	}
	drain(t, stream)
	if p.Hits() != 3 {
		t.Fatalf("attempts = %d, want 3", p.Hits())
	}
	if len(*waits) != 2 {
		t.Fatalf("backoff waits = %d, want 2", len(*waits))
	}
	for i, d := range *waits {
		if d != time.Second {
			t.Fatalf("wait[%d] = %s, want 1s from Retry-After", i, d)
		}
	}
}

func TestCampaignRateLimitRetriesThenSucceeds(t *testing.T) {
	recordBackoff(t)
	body := `{"error":{"message":"Too many requests","type":"free_campaign_global_limit","code":"free_campaign_global_limit"}}`
	p := wftestkit.StartFakeProvider(t,
		wftestkit.StatusStep(429, body),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})),
	)
	registerRetryModel(t, "campaign-test", p.BaseURL())
	stream, err := wfprovider.New().(wfcore.Provider).Stream(context.Background(), userReq("campaign-test", 2))
	if err != nil {
		t.Fatal(err)
	}
	drain(t, stream)
	if p.Hits() != 2 {
		t.Fatalf("campaign 429 hits = %d, want 2 (retry once)", p.Hits())
	}
}

func TestRateLimitExceededRetries(t *testing.T) {
	recordBackoff(t)
	p := wftestkit.StartFakeProvider(t,
		wftestkit.StatusStep(429, `{"error":{"message":"Rate limit reached","code":"rate_limit_exceeded"}}`),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
	)
	registerRetryModel(t, "rl-test", p.BaseURL())
	stream, err := wfprovider.New().(wfcore.Provider).Stream(context.Background(), userReq("rl-test", 2))
	if err != nil {
		t.Fatal(err)
	}
	drain(t, stream)
	if p.Hits() != 2 {
		t.Fatalf("rate_limit_exceeded hits = %d, want 2", p.Hits())
	}
}

func TestPermanentQuotaAndAuthFailFast(t *testing.T) {
	recordBackoff(t)
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"insufficient_quota", 429, `{"error":{"message":"You exceeded your current quota","code":"insufficient_quota"}}`},
		{"billing_not_active", 429, `{"error":{"message":"billing_not_active","code":"billing_not_active"}}`},
		{"quota_exceeded_free_model", 429, `{"error":{"message":"quota exceeded for this free model","type":"rate_limit_exceeded_error"}}`},
		{"unauthorized", 401, `{"error":{"message":"invalid api key"}}`},
		{"forbidden", 403, `{"error":{"message":"forbidden"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := wftestkit.StartFakeProvider(t,
				wftestkit.StatusStep(tc.status, tc.body),
				wftestkit.TextStep(wftestkit.SSEOpenAIText("should-not-run", "stop", nil)),
			)
			registerRetryModel(t, "failfast-"+tc.name, p.BaseURL())
			_, err := wfprovider.New().(wfcore.Provider).Stream(context.Background(), userReq("failfast-"+tc.name, 3))
			if wfcore.CodeOf(err) != wfcore.WF2001 {
				t.Fatalf("code = %v (%v), want WF2001", wfcore.CodeOf(err), err)
			}
			if p.Hits() != 1 {
				t.Fatalf("hits = %d, want 1 (no retry)", p.Hits())
			}
		})
	}
}

func TestRetryAfterMsHonored(t *testing.T) {
	waits := recordBackoff(t)
	rl := `{"error":{"message":"slow down","code":"rate_limit_exceeded"}}`
	p := wftestkit.StartFakeProvider(t,
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After-Ms": "250"}, Body: &rl},
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
	)
	registerRetryModel(t, "retry-ms", p.BaseURL())
	stream, err := wfprovider.New().(wfcore.Provider).Stream(context.Background(), userReq("retry-ms", 2))
	if err != nil {
		t.Fatal(err)
	}
	drain(t, stream)
	if len(*waits) != 1 || (*waits)[0] != 250*time.Millisecond {
		t.Fatalf("waits = %v, want [250ms]", *waits)
	}
}

func TestBackoffHonorsContextCancel(t *testing.T) {
	restore := wfprovider.SetBackoffForTest(func(ctx context.Context, d time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	})
	t.Cleanup(restore)
	p := wftestkit.StartFakeProvider(t,
		wftestkit.StatusStep(429, `{"error":{"message":"slow down","code":"rate_limit_exceeded"}}`),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("late", "stop", nil)),
	)
	registerRetryModel(t, "cancel-test", p.BaseURL())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := wfprovider.New().(wfcore.Provider).Stream(ctx, userReq("cancel-test", 3))
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for p.Hits() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backoff ignored context cancellation")
	}
}
