package wfengine_test

import (
	"context"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

type gateProvider struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *gateProvider) Stream(context.Context, *wfcore.Request) (wfcore.Stream, error) {
	p.once.Do(func() { close(p.started) })
	<-p.release
	return &oneShotStream{deltas: []wfcore.Delta{{Text: "ok", FinishReason: message.StopEndTurn}}}, nil
}

type oneShotStream struct{ deltas []wfcore.Delta }

func (s *oneShotStream) Next() (wfcore.Delta, bool, error) {
	if len(s.deltas) == 0 {
		return wfcore.Delta{}, false, nil
	}
	d := s.deltas[0]
	s.deltas = s.deltas[1:]
	return d, true, nil
}

func TestOneRunPerChain(t *testing.T) {
	prov := &gateProvider{started: make(chan struct{}), release: make(chan struct{})}
	eng := wfengine.New(wfengine.Options{Provider: prov})
	chain := wfcore.ChainID("c1")
	done := make(chan error, 1)
	go func() {
		_, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: chain, MaxTurns: 2})
		done <- err
	}()
	<-prov.started

	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: chain, MaxTurns: 2}); wfcore.CodeOf(err) != wfcore.WF9005 {
		t.Fatalf("second run err = %v, want WF9005", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = eng.Steer(context.Background(), chain, []message.Message{message.ItemUser{
				ID: message.MessageID("s"), Gen: 1,
				Content: []message.Content{{Type: "text", Text: "steer"}},
			}})
			_ = eng.FollowUp(context.Background(), chain, nil)
		}(i)
	}
	wg.Wait()
	close(prov.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// A finished chain accepts the next run again.
	prov.release = make(chan struct{})
	close(prov.release)
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: chain, MaxTurns: 1}); err != nil {
		t.Fatalf("post-run turn: %v", err)
	}
}
