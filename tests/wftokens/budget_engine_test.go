package wftokens_test

import (
	"context"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

type usageProvider struct{ calls int }

func (p *usageProvider) Stream(context.Context, *wfcore.Request) (wfcore.Stream, error) {
	p.calls++
	u := wfcore.Usage{InputTokens: 100, OutputTokens: 10, TotalTokens: 110}
	return &usageStream{deltas: []wfcore.Delta{
		{Text: "ok"},
		{FinishReason: message.StopEndTurn, Usage: &u},
	}}, nil
}

type usageStream struct{ deltas []wfcore.Delta }

func (s *usageStream) Next() (wfcore.Delta, bool, error) {
	if len(s.deltas) == 0 {
		return wfcore.Delta{}, false, nil
	}
	d := s.deltas[0]
	s.deltas = s.deltas[1:]
	return d, true, nil
}

// AC-4 end to end: the cap refuses the next request before the provider is
// called, and the account keeps the call that already happened.
func TestBudgetStopsBeforeProviderCall(t *testing.T) {
	cfg := testConfig(100_000)
	cfg.Budget.MaxSessionInput = 100
	m := tokens.New(cfg, nil)

	p := &usageProvider{}
	eng := wfengine.New(wfengine.Options{Provider: p})
	cx := func() *wfcore.TurnCtx {
		return &wfcore.TurnCtx{
			Chain:    "budget",
			Messages: []message.Message{userMsg("hello")},
			Model:    "m",
			MaxTurns: 1,
			Meter:    m,
		}
	}
	if _, err := eng.RunTurn(context.Background(), cx()); err != nil {
		t.Fatal(err)
	}
	if p.calls != 1 {
		t.Fatalf("provider calls = %d, want 1", p.calls)
	}
	_, err := eng.RunTurn(context.Background(), cx())
	if wfcore.CodeOf(err) != wfcore.WF4110 {
		t.Fatalf("second turn error = %v, want WF4110", err)
	}
	if p.calls != 1 {
		t.Fatalf("provider was called after the cap: %d", p.calls)
	}
	if u := m.Usage(); u.Prompt != 100 || u.Completion != 10 {
		t.Fatalf("account = %+v, want the completed call", u)
	}
}

type recordingCounter struct {
	calls int
	n     uint64
}

func (c *recordingCounter) CountTokens(context.Context, string, []byte, []message.Message) (uint64, error) {
	c.calls++
	return c.n, nil
}

// The engine asks for an exact count only once the estimate is near the window,
// and primes the meter with it.
func TestExactCountOnlyNearWindow(t *testing.T) {
	cfg := testConfig(1000)
	cfg.CountTokensThresholdPct = 60
	m := tokens.New(cfg, nil)
	counter := &recordingCounter{n: 900}
	p := &usageProvider{}
	eng := wfengine.New(wfengine.Options{Provider: p})

	small := &wfcore.TurnCtx{
		Chain: "small", Model: "m", MaxTurns: 1, Meter: m, Counter: counter,
		Messages: []message.Message{userMsg("hi")},
	}
	if _, err := eng.RunTurn(context.Background(), small); err != nil {
		t.Fatal(err)
	}
	if counter.calls != 0 {
		t.Fatalf("exact count requested for a small context: %d", counter.calls)
	}

	big := &wfcore.TurnCtx{
		Chain: "big", Model: "m", MaxTurns: 1, Meter: m, Counter: counter,
		Messages: []message.Message{userMsg(strings.Repeat("x", 4000))},
	}
	if _, err := eng.RunTurn(context.Background(), big); err != nil {
		t.Fatal(err)
	}
	if counter.calls != 1 {
		t.Fatalf("exact count calls = %d, want 1", counter.calls)
	}
}

// Prime installs an exact anchor without touching the account.
func TestPrimeUsesExactCountWithoutBilling(t *testing.T) {
	m := tokens.New(testConfig(1000), nil)
	msgs := []message.Message{userMsg(strings.Repeat("x", 4000))}
	m.Projected(msgs, "m")
	q := m.Prime(777, "m")
	if q.Stale || q.Tokens != 777 || q.UsageTokens != 777 {
		t.Fatalf("primed projection = %+v", q)
	}
	if p := m.Projected(msgs, "m"); p.Tokens != 777 || p.SurfaceDelta != 0 {
		t.Fatalf("projection after prime = %+v", p)
	}
	if u := m.Usage(); u != (tokens.Usage{}) {
		t.Fatalf("prime entered the account: %+v", u)
	}
}
