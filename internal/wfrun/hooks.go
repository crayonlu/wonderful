package wfrun

import (
	"context"
	"strconv"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfhooks"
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
