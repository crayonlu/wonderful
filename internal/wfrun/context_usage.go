package wfrun

import (
	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// defaultContextWindow matches the context.tokens / context.compact config
// default when neither plugin supplies a configured window.
const defaultContextWindow = 200_000

// durableTailBounds the number of recent durable entries read for the fallback
// estimate so a large transcript cannot stall roster recomputation.
const durableTail = 64

// recordUsage stores the authoritative token usage of the latest turn.
func (r *runtime) recordUsage(u wfcore.Usage) {
	used := u.TotalTokens
	if used <= 0 {
		used = u.InputTokens + u.OutputTokens
	}
	if used < 0 {
		used = 0
	}
	r.stateMu.Lock()
	r.lastUsedTokens = used
	r.stateMu.Unlock()
}

// ContextUsage returns the current context occupancy and the model's context
// window. It is a pure read-only seam: it never blocks on a turn and never
// mutates plugin state. Both values are non-negative; zero means unknown.
func (r *runtime) ContextUsage() (usedTokens, windowTokens int) {
	r.stateMu.RLock()
	used := r.lastUsedTokens
	r.stateMu.RUnlock()
	window := r.contextWindow()
	if used <= 0 && r.sess != nil {
		used = estimateDurableTokens(r.sess)
	}
	if used < 0 {
		used = 0
	}
	if window < 0 {
		window = 0
	}
	return used, window
}

func (r *runtime) contextWindow() int {
	if r.running != nil {
		if cx := r.running.Ctx(tokens.PluginID); cx != nil {
			if m, ok := wfcore.Get[*tokens.Meter](cx); ok && m != nil {
				if w := m.ContextWindow(); w > 0 {
					return w
				}
			}
		}
	}
	if c, ok := r.comp.(interface{ WindowTokens() int }); ok && c != nil {
		if w := c.WindowTokens(); w > 0 {
			return w
		}
	}
	return defaultContextWindow
}

// estimateDurableTokens approximates occupancy from the recent durable entries
// when no turn has reported usage yet. A compaction/rewind/reset boundary drops
// the pre-boundary history, matching the view the model would actually see.
func estimateDurableTokens(sess *wfdurable.Session) int {
	entries, err := sess.EntriesPage(wfdurable.RootConversationID, 0, durableTail)
	if err != nil {
		return 0
	}
	bytes := 0
	for _, e := range entries {
		switch e.Kind {
		case wfdurable.KindCompaction, wfdurable.KindRewind, wfdurable.KindReset:
			bytes = 0
			continue
		}
		for _, m := range e.Model {
			bytes += messageTextLen(m)
		}
	}
	return bytes / 4
}

func messageTextLen(m message.Message) int {
	switch v := m.(type) {
	case message.ItemUser:
		n := 0
		for _, c := range v.Content {
			n += len(c.Text)
		}
		return n
	case message.ItemAssistant:
		n := 0
		for _, b := range v.Content {
			n += len(b.Text)
		}
		return n
	case message.ItemToolCall:
		return len(v.Arguments)
	case message.ItemToolResult:
		n := 0
		for _, c := range v.Content {
			n += len(c.Text)
		}
		return n
	default:
		return 0
	}
}
