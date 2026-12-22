package wftokens_test

import (
	"context"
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
