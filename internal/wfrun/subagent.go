package wfrun

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// textSink collects the nested run's assistant text; HeadlessResponse carries
// only the stop reason and usage.
type textSink struct{ b strings.Builder }

func (s *textSink) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	if d, ok := ev.(wfcore.TextDelta); ok {
		s.b.WriteString(d.Text)
	}
	return nil
}

func (s *textSink) text() string { return strings.TrimSpace(s.b.String()) }

// subDepthKey carries the nesting depth so a subagent cannot recursively spawn
// itself forever.
type subDepthKey struct{}

// maxSubagentDepth bounds nested headless runs. Each level costs a full graph.
const maxSubagentDepth = 2

// bindSubagentRunner points the in-process runtime at a nested headless run.
// Without this the spawn tools exist but every spawn reports "no runner".
func bindSubagentRunner(running *wfcore.Running, parent string) {
	cx := running.Ctx(wfsubagent.PluginID)
	if cx == nil {
		return
	}
	rt, ok := wfcore.Get[*wfsubagent.Runtime](cx)
	if !ok || rt == nil {
		return
	}
	rt.SetRunner(wfsubagent.FuncRunner(func(ctx context.Context, req wfsubagent.SpawnReq) (wfsubagent.Result, error) {
		depth, _ := ctx.Value(subDepthKey{}).(int)
		if depth >= maxSubagentDepth {
			return wfsubagent.Result{
				StopReason: wfsubagent.StopError,
				Output:     fmt.Sprintf("subagent nesting limit (%d) reached", maxSubagentDepth),
			}, nil
		}
		sid := req.Name
		if sid == "" {
			sid = fmt.Sprintf("sub-%d", time.Now().UnixNano())
		}
		// The spawn tool returns immediately and the engine cancels the tool
		// batch context right after; the subagent must outlive that batch.
		base := context.WithValue(context.WithoutCancel(ctx), subDepthKey{}, depth+1)
		timeout := 10 * time.Minute
		if req.Timeout > 0 {
			timeout = req.Timeout
		}
		runCtx, cancel := context.WithTimeout(base, timeout)
		defer cancel()
		sink := &textSink{}
		resp, err := wfcli.HeadlessRun(
			runCtx,
			wfcli.HeadlessRequest{Prompt: req.Prompt, SessionID: parent + "-" + sid, MaxTurns: 8, Retries: 4, Sink: sink},
		)
		if err != nil {
			return wfsubagent.Result{StopReason: wfsubagent.StopError, Output: err.Error()}, nil
		}
		stop := wfsubagent.StopCompleted
		switch resp.Exit {
		case wfcore.ExitInterrupted:
			stop = wfsubagent.StopAborted
		case wfcore.ExitError:
			stop = wfsubagent.StopError
		}
		return wfsubagent.Result{Output: sink.text(), StopReason: stop, Usage: int(resp.Usage.TotalTokens)}, nil
	}))
}
