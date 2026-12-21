package wftask_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfengine"
	"github.com/crayonlu/wonderful/internal/wftask"
)

type obsProvider struct {
	steps [][]wfcore.Delta
	n     int
}

func (p *obsProvider) Stream(context.Context, *wfcore.Request) (wfcore.Stream, error) {
	i := p.n
	if i >= len(p.steps) {
		i = len(p.steps) - 1
	}
	p.n++
	return &obsStream{d: p.steps[i]}, nil
}

type obsStream struct{ d []wfcore.Delta }

func (s *obsStream) Next() (wfcore.Delta, bool, error) {
	if len(s.d) == 0 {
		return wfcore.Delta{}, false, nil
	}
	d := s.d[0]
	s.d = s.d[1:]
	return d, true, nil
}

type obsTool struct{}

func (obsTool) Schema() json.RawMessage                              { return json.RawMessage(`{"type":"object"}`) }
func (obsTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelSafe }
func (obsTool) RequiresCapability() wfcore.CapabilityMask            { return 0 }
func (obsTool) IsReadOnly() bool                                     { return true }
func (obsTool) RequiresUserInteraction() bool                        { return false }
func (obsTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Content: "file"}, nil
}

func TestEngineWritesLiveAndTaskRecords(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	if _, err := s.AppendUser(context.Background(), conv, "run"); err != nil {
		t.Fatal(err)
	}
	call := message.ItemToolCall{ID: "c1", Name: "read", Arguments: json.RawMessage(`{}`)}
	prov := &obsProvider{steps: [][]wfcore.Delta{
		{{Text: "hi"}, {ToolCall: &call, FinishReason: message.StopToolUse}},
		{{Text: "done", FinishReason: message.StopEndTurn}},
	}}
	eng := wfengine.New(wfengine.Options{
		Provider: prov, Tools: map[string]wfcore.Tool{"read": obsTool{}},
	})
	mgr := wftask.New(s)
	obs := wftask.NewObserver(mgr, conv)
	cx := &wfcore.TurnCtx{Chain: "c", Model: "m", MaxTurns: 4, Log: s.ConversationLog(conv), Live: obs}
	if _, err := eng.RunTurn(context.Background(), cx); err != nil {
		t.Fatal(err)
	}
	tasks := mgr.Tasks()
	genCount, toolDone := 0, 0
	for _, task := range tasks {
		switch task.Kind {
		case wftask.KindGeneration:
			genCount++
			if task.Status != wftask.StatusDone {
				t.Fatalf("generation task status = %s", task.Status)
			}
		case wftask.KindTool:
			if task.Status == wftask.StatusDone {
				toolDone++
			}
		}
	}
	if genCount != 2 || toolDone != 1 {
		t.Fatalf("gen=%d toolDone=%d tasks=%+v", genCount, toolDone, tasks)
	}
	live := mgr.Live(conv)
	if live.Run != nil {
		t.Fatalf("run still live: %+v", live.Run)
	}
	if live.Tools["c1"] == nil || live.Tools["c1"].Status != "done" {
		t.Fatalf("tool slot = %+v", live.Tools)
	}
}
