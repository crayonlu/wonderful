package wftokens_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

func testConfig(window int) tokens.Config {
	c := tokens.DefaultConfig()
	c.LedgerPath = "none"
	c.ContextWindow = window
	c.WarnPct = []int{70, 90}
	c.CacheTTLSecs = 300
	c.MissNoiseFloor = 1024
	return c
}

func userMsg(text string) message.Message {
	return message.ItemUser{ID: "u1", Content: []message.Content{{Type: "text", Text: text}}}
}

func asstMsg(text string) message.Message {
	return message.ItemAssistant{Content: []message.AssistantBlock{{Type: "text", Text: text}}}
}

// AC-2: after one main-loop observation the projection equals the anchored
// prompt+completion plus the estimate for the messages that follow it.
func TestProjectedEqualsAnchorAfterObserve(t *testing.T) {
	m := tokens.New(testConfig(100_000), nil)
	msgs := []message.Message{userMsg("hello")}
	if p := m.Projected(msgs, "m"); !p.Stale || p.Tokens == 0 {
		t.Fatalf("fresh projection = %+v, want stale but positive", p)
	}
	ctx := context.Background()
	if err := m.Observe(ctx, wfcore.UsageObservation{
		Model: "m", Usage: wfcore.Usage{InputTokens: 100, OutputTokens: 20}, MainLoop: true,
	}); err != nil {
		t.Fatal(err)
	}
	p := m.Projected(msgs, "m")
	if p.Stale {
		t.Fatalf("projection stale after observe: %+v", p)
	}
	if p.UsageTokens != 120 || p.SurfaceDelta != 0 || p.Tokens != 120 {
		t.Fatalf("projection = %+v, want 120 anchored with no surface change", p)
	}

	// Messages after the anchor grow the surface as a signed delta.
	msgs = append(msgs, asstMsg("a longer assistant reply that follows the anchor"))
	p2 := m.Projected(msgs, "m")
	if p2.UsageTokens != 120 || p2.SurfaceDelta <= 0 || int64(p2.Tokens) != 120+p2.SurfaceDelta {
		t.Fatalf("surface projection = %+v", p2)
	}
	if p2.Stale {
		t.Fatal("surface projection must keep the anchor")
	}
}

// AC-2: a compaction shrinks the surface and keeps the provider anchor, so the
// projection drops without a full re-estimate (deepseek's signed surface delta).
func TestCompactionRepricesWithoutDroppingAnchor(t *testing.T) {
	m := tokens.New(testConfig(100_000), nil)
	msgs := []message.Message{userMsg(strings.Repeat("x", 8000))}
	for i := 0; i < 6; i++ {
		msgs = append(msgs, asstMsg(strings.Repeat("y", 2000)))
	}
	m.Projected(msgs, "m")
	if err := m.Observe(context.Background(), wfcore.UsageObservation{
		Model: "m", Usage: wfcore.Usage{InputTokens: 5000, OutputTokens: 100}, MainLoop: true,
	}); err != nil {
		t.Fatal(err)
	}
	full := m.Projected(msgs, "m")
	if full.Stale || full.Tokens != 5100 {
		t.Fatalf("anchored projection = %+v", full)
	}

	m.NoteCompaction()
	compacted := []message.Message{userMsg("compacted summary"), msgs[len(msgs)-1]}
	p := m.Projected(compacted, "m")
	if p.Stale {
		t.Fatal("compaction must keep the anchor")
	}
	if p.UsageTokens != 5100 || p.SurfaceDelta >= 0 {
		t.Fatalf("compaction projection = %+v, want a negative delta", p)
	}
	if int64(p.Tokens) != 5100+p.SurfaceDelta || p.Tokens >= full.Tokens {
		t.Fatalf("compaction did not shrink: before %d after %d", full.Tokens, p.Tokens)
	}

	// A model switch has no reusable anchor.
	m.Invalidate("model_switch")
	if q := m.Projected(compacted, "m2"); !q.Stale || q.UsageTokens != 0 {
		t.Fatalf("model switch projection = %+v, want stale", q)
	}
}

// AC-3: estimates never enter the account. A meter that never observed reports
// zero usage while still projecting a positive occupancy.
func TestUsageIsNeverEstimated(t *testing.T) {
	m := tokens.New(testConfig(100_000), nil)
	msgs := []message.Message{userMsg(strings.Repeat("x", 4000))}
	p := m.Projected(msgs, "m")
	if p.Tokens == 0 {
		t.Fatal("projection must be positive without any observation")
	}
	if u := m.Usage(); u != (tokens.Usage{}) {
		t.Fatalf("usage leaked estimates: %+v", u)
	}
	ctx := context.Background()
	first := wfcore.Usage{InputTokens: 100, OutputTokens: 20}
	if err := m.Observe(ctx, wfcore.UsageObservation{Model: "m", Usage: first, MainLoop: true}); err != nil {
		t.Fatal(err)
	}
	u1 := m.Usage()
	if u1.Prompt != 100 || u1.Completion != 20 {
		t.Fatalf("usage = %+v", u1)
	}
	second := wfcore.Usage{InputTokens: 50, OutputTokens: 5}
	if err := m.Observe(ctx, wfcore.UsageObservation{Model: "m", Usage: second, MainLoop: true}); err != nil {
		t.Fatal(err)
	}
	u2 := m.Usage()
	if u2.Prompt != 150 || u2.Completion != 25 {
		t.Fatalf("usage not monotonic: %+v", u2)
	}
	if u1.Prompt > u2.Prompt || u1.Completion > u2.Completion {
		t.Fatal("usage decreased")
	}
}

// AC-8: each waterline fires once per crossing and again after invalidation.
func TestWarnThresholdsFireOncePerCrossing(t *testing.T) {
	m := tokens.New(testConfig(1000), nil)
	ctx := context.Background()
	msgs := []message.Message{userMsg("hi")}

	observe := func(prompt int) {
		t.Helper()
		m.Projected(msgs, "m")
		if err := m.Observe(ctx, wfcore.UsageObservation{
			Model: "m", Usage: wfcore.Usage{InputTokens: prompt}, MainLoop: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	warns := func() []int {
		var out []int
		for _, w := range m.Warnings(m.Projected(msgs, "m")) {
			out = append(out, w.Percent)
		}
		return out
	}

	observe(750)
	if got := warns(); len(got) != 1 || got[0] != 70 {
		t.Fatalf("warnings = %v, want [70]", got)
	}
	if got := warns(); len(got) != 0 {
		t.Fatalf("warning repeated in the same turn: %v", got)
	}
	observe(950)
	if got := warns(); len(got) != 1 || got[0] != 90 {
		t.Fatalf("warnings = %v, want [90]", got)
	}
	m.Invalidate("model_switch")
	observe(750)
	if got := warns(); len(got) != 1 || got[0] != 70 {
		t.Fatalf("warnings after reset = %v, want [70] again", got)
	}
}

// The estimator converges to the injected tokens-per-unit ratio within 5%.
func TestRatioEmaConvergesWithinFivePercent(t *testing.T) {
	m := tokens.New(testConfig(200_000), nil)
	ctx := context.Background()
	// Alternating sizes so the ratio and the fixed overhead are separable.
	texts := []string{strings.Repeat("a", 2000), strings.Repeat("a", 4000)}
	const trueRatio, overhead = 0.5, 40.0
	for i := 0; i < 24; i++ {
		text := texts[i%2]
		msgs := []message.Message{userMsg(text)}
		m.Projected(msgs, "")
		units := float64(len(text))
		prompt := int(units*trueRatio + overhead)
		if err := m.Observe(ctx, wfcore.UsageObservation{
			Model: "", Usage: wfcore.Usage{InputTokens: prompt}, MainLoop: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	got := float64(m.CountText(texts[1]))
	want := float64(len(texts[1])) * trueRatio
	if diff := got - want; diff < -0.05*want || diff > 0.05*want {
		t.Fatalf("estimate %.0f, want %.0f ±5%%", got, want)
	}
}

// AC-4: once the input cap is reached the next request is refused and the
// account keeps the calls that did happen.
func TestBudgetRefusesNextRequest(t *testing.T) {
	cfg := testConfig(100_000)
	cfg.Budget.MaxSessionInput = 100
	m := tokens.New(cfg, nil)
	ctx := context.Background()
	if err := m.Budget(ctx); err != nil {
		t.Fatalf("fresh budget: %v", err)
	}
	msgs := []message.Message{userMsg("hello")}
	m.Projected(msgs, "m")
	if err := m.Observe(ctx, wfcore.UsageObservation{
		Model: "m", Usage: wfcore.Usage{InputTokens: 100, OutputTokens: 20}, MainLoop: true,
	}); err != nil {
		t.Fatal(err)
	}
	err := m.Budget(ctx)
	if wfcore.CodeOf(err) != wfcore.WF4110 {
		t.Fatalf("budget error = %v, want WF4110", err)
	}
	if u := m.Usage(); u.Prompt != 100 || u.Completion != 20 {
		t.Fatalf("account lost after refusal: %+v", u)
	}
}

// AC-5: cache misses are attributed to idle, model switch, compaction and prefix
// change; no prior signal means no attribution.
func TestCacheMissClassification(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	prev := tokens.CacheStateForTest{
		Reported: true, CacheRead: 9000, Prompt: 10_000, Model: "m", At: base,
	}
	cases := []struct {
		name     string
		prev     tokens.CacheStateForTest
		hasPrev  bool
		in       tokens.CacheInputForTest
		wantKind tokens.MissKind
		wantNil  bool
	}{
		{
			name: "idle", prev: prev, hasPrev: true,
			in:       tokens.CacheInputForTest{Prompt: 10_000, Model: "m", At: base.Add(10 * time.Minute)},
			wantKind: tokens.MissIdle,
		},
		{
			name: "model switch", prev: prev, hasPrev: true,
			in:       tokens.CacheInputForTest{Prompt: 10_000, Model: "other", At: base.Add(time.Second)},
			wantKind: tokens.MissModelSwitch,
		},
		{
			name: "compaction", prev: prev, hasPrev: true,
			in: tokens.CacheInputForTest{Prompt: 10_000, Model: "m", At: base.Add(time.Second),
				AfterCompaction: true},
			wantKind: tokens.MissCompaction,
		},
		{
			name: "prefix changed", prev: prev, hasPrev: true,
			in: tokens.CacheInputForTest{Prompt: 10_000, CacheRead: 4000, Model: "m",
				At: base.Add(time.Second)},
			wantKind: tokens.MissPrefixChanged,
		},
		{
			name:    "no prior signal",
			prev:    tokens.CacheStateForTest{},
			in:      tokens.CacheInputForTest{Prompt: 10_000, Model: "m", At: base.Add(time.Second)},
			wantNil: true,
		},
		{
			name: "provider never reports cache", prev: tokens.CacheStateForTest{Reported: false,
				CacheRead: 9000, Prompt: 10_000, Model: "m", At: base}, hasPrev: true,
			in:      tokens.CacheInputForTest{Prompt: 10_000, Model: "m", At: base.Add(time.Second)},
			wantNil: true,
		},
		{
			name: "below noise floor", prev: tokens.CacheStateForTest{Reported: true,
				CacheRead: 9000, Prompt: 10_000, Model: "m", At: base}, hasPrev: true,
			in: tokens.CacheInputForTest{Prompt: 10_000, CacheRead: 8500, Model: "m",
				At: base.Add(time.Second)},
			wantNil: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := tokens.ClassifyCacheForTest(tc.prev, tc.hasPrev, tc.in)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("miss = %+v, want none", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("miss = nil, want %s", tc.wantKind)
			}
			if got.Kind != tc.wantKind {
				t.Fatalf("miss kind = %s, want %s", got.Kind, tc.wantKind)
			}
		})
	}
}
