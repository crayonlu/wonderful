package wfrun

import (
	"context"
	"strconv"

	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfhooks"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
	"github.com/crayonlu/wonderful/internal/wfteam"
)

// maxStopBlocks caps how many times a Stop hook may ask for another turn, so a
// broken hook cannot loop forever.
const maxStopBlocks = 3

func newHooksEngine(running *wfcore.Running, sessionID string) *wfhooks.Engine {
	if cx := running.Ctx(wfhooks.PluginID); cx != nil {
		if d, ok := wfcore.Get[*wfhooks.Dispatcher](cx); ok && d != nil {
			return wfhooks.NewEngine(d, sessionID, workspace())
		}
	}
	return nil
}

// wireHookEvents connects the remaining hook producers to the hooks engine
// (BF-0601-EVENTS): ask_user questions fire Notification, team board
// mutations fire TaskCreated/TaskCompleted/TeammateIdle, and the subagent
// runtime fires SubagentStart/SubagentStop. PostToolUseFailure is emitted by
// the hooks plugin's own post-tool seam.
func wireHookEvents(ctx context.Context, running *wfcore.Running, e *wfhooks.Engine) {
	if e == nil {
		return
	}
	if cx := running.Ctx(wfask.PluginID); cx != nil {
		if svc, ok := wfcore.Get[*wfask.Service](cx); ok && svc != nil {
			svc.SetNotifier(func(kind, msg string) { e.Notification(ctx, kind, msg) })
		}
	}
	if cx := running.Ctx(wfteam.PluginID); cx != nil {
		if b, ok := wfcore.Get[*wfteam.Board](cx); ok && b != nil {
			b.SetObserver(func(n wfteam.Notice) {
				switch n.Kind {
				case wfteam.NoticeCreated:
					e.TaskCreated(ctx, n.Task.ID, n.Task.Subject)
				case wfteam.NoticeCompleted:
					e.TaskCompleted(ctx, n.Task.ID, n.Task.Subject)
				case wfteam.NoticeIdle:
					e.TeammateIdle(ctx, n.Member)
				}
			})
		}
	}
	if cx := running.Ctx(wfsubagent.PluginID); cx != nil {
		if rt, ok := wfcore.Get[*wfsubagent.Runtime](cx); ok && rt != nil {
			rt.SetSink(func(ev wfsubagent.Event) {
				switch ev.Type {
				case "start":
					e.SubagentStart(ctx, ev.ID, ev.Name, string(ev.Kind))
				case "stop":
					e.SubagentStop(ctx, ev.ID, ev.Name, string(ev.StopReason))
				}
			})
		}
	}
}

// hooksModel avoids a typed-nil interface when hooks are disabled.
func hooksModel(e *wfhooks.Engine) wfcore.ModelHook {
	if e == nil {
		return nil
	}
	return e
}

func hooksCompact(e *wfhooks.Engine) wfcore.CompactHook {
	if e == nil {
		return nil
	}
	return e
}

// runWithStopHooks drives the turn loop. A Stop hook that blocks appends its
// reason and runs another turn, up to maxStopBlocks times.
func runWithStopHooks(ctx context.Context, engine wfcore.TurnEngine, sess *wfdurable.Session,
	conv wfdurable.ConversationID, cx *wfcore.TurnCtx, hooks *wfhooks.Engine) (*wfcore.TurnOutcome, error) {
	var total wfcore.Usage
	for round := 0; ; round++ {
		out, err := engine.RunTurn(ctx, cx)
		if err != nil {
			return nil, err
		}
		total = addUsage(total, out.Usage)
		out.Usage = total
		if out.Reason.Kind == wfcore.ExitInterrupted && hooks != nil {
			hooks.Interrupt(ctx)
		}
		if hooks == nil || out.Reason.Kind != wfcore.ExitStop {
			return out, nil
		}
		o := hooks.Stop(ctx)
		if o.Decision != wfhooks.Block || round >= maxStopBlocks {
			return out, nil
		}
		reason := o.Reason
		if reason == "" {
			reason = "the Stop hook asked for another turn"
		}
		if _, aerr := sess.AppendUserMessage(ctx, conv, message.ItemUser{
			ID:              message.MessageID("hook-stop-" + reasonID(round)),
			SyntheticReason: message.SyntheticSystemReminder,
			Content:         []message.Content{{Type: "text", Text: "[hook] " + reason}},
		}); aerr != nil {
			return out, nil
		}
	}
}

func addUsage(a, b wfcore.Usage) wfcore.Usage {
	return wfcore.Usage{
		InputTokens:      a.InputTokens + b.InputTokens,
		OutputTokens:     a.OutputTokens + b.OutputTokens,
		TotalTokens:      a.TotalTokens + b.TotalTokens,
		ReasoningTokens:  a.ReasoningTokens + b.ReasoningTokens,
		CacheReadTokens:  a.CacheReadTokens + b.CacheReadTokens,
		CacheWriteTokens: a.CacheWriteTokens + b.CacheWriteTokens,
	}
}

func reasonID(round int) string { return strconv.Itoa(round) }
