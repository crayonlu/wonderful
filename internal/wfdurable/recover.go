package wfdurable

import (
	"context"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Recover closes an interrupted turn deterministically: it synthesizes an error
// result for every tool call without one and appends a turn_end marker. It runs
// as a line-held synchronous commit, so N concurrent recoveries close a turn
// exactly once, including when one is cancelled.
func (s *Session) Recover(ctx context.Context, conv ConversationID) (int, error) {
	recovered := 0
	_, err := s.CommitSync(ctx, func(tx *Tx) error {
		recovered = 0
		tx.s.view.RLock()
		entries := tx.s.entriesLocked(conv)
		tx.s.view.RUnlock()

		lastEnd := -1
		for i, e := range entries {
			if e.Kind == KindTurnEnd {
				lastEnd = i
			}
		}
		if lastEnd == len(entries)-1 {
			return nil
		}
		// A lone user entry is the start of the next turn, not an interrupted one.
		hasProgress := false
		for _, e := range entries[lastEnd+1:] {
			if e.Kind == KindAssistant || e.Kind == KindToolResult {
				hasProgress = true
			}
		}
		if !hasProgress {
			return nil
		}
		answered := map[message.ToolCallID]bool{}
		var calls []message.ItemToolCall
		for _, e := range entries[lastEnd+1:] {
			for _, m := range e.Model {
				switch v := m.(type) {
				case message.ItemToolCall:
					calls = append(calls, v)
				case message.ItemToolResult:
					answered[v.ID] = true
				}
			}
		}
		var missing []message.ItemToolResult
		for _, c := range calls {
			if !answered[c.ID] {
				missing = append(missing, message.ItemToolResult{
					ID: c.ID, IsError: true, Gen: c.Gen,
					Content: []message.Content{{Type: "text", Text: "tool call interrupted by process restart"}},
				})
			}
		}
		gen := message.Generation(1)
		if len(entries) > 0 {
			gen = entries[len(entries)-1].Gen
		}
		if len(missing) > 0 {
			msgs := make([]message.Message, len(missing))
			for i, r := range missing {
				msgs[i] = r
			}
			tx.Append(conv, KindToolResult, gen, msgs, map[string]any{"recovered": true})
		}
		tx.Append(conv, KindTurnEnd, gen, nil, map[string]any{
			"reason": string(wfcore.ExitInterrupted), "recovered": true,
		})
		recovered = len(missing)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return recovered, nil
}
