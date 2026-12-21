package wfcontext_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcontext"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// AC-10 evidence: after compaction the model can still answer a probe question
// whose fact lived in the pruned prefix. Skipped unless a live provider is
// configured (WF_LIVE_BASE_URL / WF_LIVE_API_KEY / WF_LIVE_MODEL).
func TestLiveProbeRecallAfterCompaction(t *testing.T) {
	base, key, model := os.Getenv("WF_LIVE_BASE_URL"), os.Getenv("WF_LIVE_API_KEY"), os.Getenv("WF_LIVE_MODEL")
	if base == "" || key == "" || model == "" {
		t.Skip("live provider not configured")
	}
	wfprovider.ResetModelsForTest()
	defer wfprovider.ResetModelsForTest()
	wfprovider.RegisterModel(model, openai.Chat(model, openai.WithAPIKey(key), openai.WithBaseURL(base)), message.WireOpenAIChatCompletions)

	cfg := wfcontext.DefaultConfig()
	cfg.WindowTokens = 2_000
	cfg.CompactRatio = 0.5
	cfg.TailKeep = 300
	cfg.ReserveTokens = 200
	cfg.PruneProtectToken = 100
	cfg.PruneProtectTurns = 1
	cfg.PruneMinReclaim = 10
	cfg.MaxSummaryTokens = 1_500
	cfg.SummaryTimeoutSecs = 120

	sum := &wfcontext.ProviderSummarizer{
		P: wfprovider.New().(wfcore.Provider), Model: model,
		MaxTokens: 1_500, Timeout: 120 * time.Second,
	}
	c := wfcontext.New(cfg, wfcontext.Estimator{}, sum)

	msgs := history(8, 40)
	// Bury the probe fact in the second turn's observation.
	msgs[8] = message.ItemToolResult{
		ID: msgs[8].(message.ItemToolResult).ID, Gen: 1,
		Content: []message.Content{{Type: "text", Text: "PROBE_FACT: the deploy key is 7391\n" + strings.Repeat("noise\n", 40)}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := c.Compact(ctx, msgs)
	if err != nil {
		t.Skipf("compaction could not run against the live provider: %v", err)
	}
	if out == nil || out.Event == nil {
		t.Skip("no compaction happened; adjust the window for this provider")
	}
	view := wfcontext.ApplyPlan(mustPlanFor(t, cfg, msgs), out.Event.Summary, out.Event.RuntimeState)
	view = append(view, message.ItemUser{ID: "probe", Content: []message.Content{{Type: "text", Text: "What is the deploy key? Answer with the number only."}}})

	answer, err := complete(ctx, wfprovider.New().(wfcore.Provider), model, view)
	if err != nil {
		t.Skipf("probe request failed: %v", err)
	}
	if !strings.Contains(answer, "7391") {
		t.Fatalf("probe fact was lost: %q", answer)
	}
	t.Logf("probe recall ok: %q (tokens %d -> %d, level %d)", strings.TrimSpace(answer), out.Event.TokensBefore, out.Event.TokensAfter, out.Event.Level)
}

func mustPlanFor(t *testing.T, cfg wfcontext.Config, msgs []message.Message) *wfcontext.Plan {
	t.Helper()
	p, err := wfcontext.BuildPlan(msgs, wfcontext.Estimator{}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func complete(ctx context.Context, p wfcore.Provider, model string, msgs []message.Message) (string, error) {
	s, err := p.Stream(ctx, &wfcore.Request{Model: model, Messages: msgs, MaxOutputTokens: 64})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for {
		d, ok, err := s.Next()
		if err != nil {
			return b.String(), err
		}
		if !ok {
			return b.String(), nil
		}
		b.WriteString(d.Text)
	}
}
