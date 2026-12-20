package wfcore_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/conformance"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

type mockTurnEngine struct{}

func (mockTurnEngine) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{ID: "test.turn-engine", Version: "1.0.0", Kind: wfcore.KindTurnEngine, ABI: wfcore.PluginABI}
}
func (mockTurnEngine) Init(*wfcore.PluginCtx) error { return nil }
func (mockTurnEngine) Shutdown()                    {}
func (mockTurnEngine) RunTurn(context.Context, *wfcore.TurnCtx) (*wfcore.TurnOutcome, error) {
	return &wfcore.TurnOutcome{Reason: wfcore.ExitReason{Kind: wfcore.ExitStop}}, nil
}
func (mockTurnEngine) Steer(context.Context, wfcore.ChainID, []message.Message) error    { return nil }
func (mockTurnEngine) FollowUp(context.Context, wfcore.ChainID, []message.Message) error { return nil }
func (mockTurnEngine) Interrupt(context.Context, wfcore.ChainID, wfcore.Cause) error     { return nil }

type mockStream struct{}

func (mockStream) Next() (wfcore.Delta, bool, error) { return wfcore.Delta{}, false, nil }

type mockProvider struct{}

func (mockProvider) Stream(context.Context, *wfcore.Request) (wfcore.Stream, error) {
	return mockStream{}, nil
}

type mockSessionStore struct{}

func (mockSessionStore) Append(message.SessionEvent) (wfcore.Seq, error) { return 1, nil }
func (mockSessionStore) Replay(wfcore.Seq) (message.Projection, error)   { return mockProjection{}, nil }

type mockProjection struct{}

func (mockProjection) Messages() []message.Message { return nil }

type mockTool struct{}

func (mockTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (mockTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (mockTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (mockTool) IsReadOnly() bool                          { return true }
func (mockTool) RequiresUserInteraction() bool             { return false }
func (mockTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Content: "ok"}, nil
}

type mockCompactor struct{}

func (mockCompactor) Compact(context.Context, *wfcore.CompactionRequest) (*wfcore.CompactionResult, error) {
	return &wfcore.CompactionResult{}, nil
}

// TestConformanceSuiteMockImplementations proves every capability interface has a
// runnable conformance suite and at least one mock implementation passes it.
func TestConformanceSuiteMockImplementations(t *testing.T) {
	conformance.TurnEngine(t, mockTurnEngine{})
	conformance.Provider(t, mockProvider{})
	conformance.SessionStore(t, mockSessionStore{})
	conformance.Tool(t, mockTool{})
	conformance.Compactor(t, mockCompactor{})
}

func TestConformanceRequiresABIMatch(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.goodabi", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}, nil, nil)
	if _, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.goodabi"}}); err != nil {
		t.Fatalf("matching ABI should pass: %v", err)
	}
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.badabi", Version: "1.0.0", Kind: wfcore.KindTool, ABI: 99}, nil, nil)
	if _, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.badabi"}}); wfcore.CodeOf(err) != wfcore.WF1005 {
		t.Fatalf("mismatched ABI: want WF1005, got %v", err)
	}
}
