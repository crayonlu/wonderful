package wfdurable

import (
	"context"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// ConversationLog binds a Session and one conversation to the engine's TurnLog
// seam. Every engine step commits before it continues.
type ConversationLog struct {
	S    *Session
	Conv ConversationID
}

// ConversationLog returns the engine-facing log for one conversation.
func (s *Session) ConversationLog(conv ConversationID) *ConversationLog {
	return &ConversationLog{S: s, Conv: conv}
}

// Recover closes any interrupted turn before the next request.
func (l *ConversationLog) Recover() error {
	_, err := l.S.Recover(context.Background(), l.Conv)
	return err
}

// NextGeneration returns the generation the next turn should use.
func (l *ConversationLog) NextGeneration() message.Generation {
	entries := l.S.Entries(l.Conv)
	if len(entries) == 0 {
		return 1
	}
	last := entries[len(entries)-1]
	if last.Kind == KindTurnEnd {
		return last.Gen + 1
	}
	return last.Gen
}

// Messages implements wfcore.TurnLog.
func (l *ConversationLog) Messages() ([]message.Message, error) {
	return l.S.Context(l.Conv)
}

// RecordAssistant implements wfcore.TurnLog.
func (l *ConversationLog) RecordAssistant(gen message.Generation, a message.ItemAssistant, calls []message.ItemToolCall) error {
	model := make([]message.Message, 0, 1+len(calls))
	model = append(model, a)
	for _, c := range calls {
		model = append(model, c)
	}
	_, err := l.S.Commit(context.Background(), func(tx *Tx) error {
		tx.Append(l.Conv, KindAssistant, gen, model, nil)
		return nil
	})
	return err
}

// RecordToolResults implements wfcore.TurnLog.
func (l *ConversationLog) RecordToolResults(gen message.Generation, results []message.ItemToolResult) error {
	if len(results) == 0 {
		return nil
	}
	model := make([]message.Message, len(results))
	for i, r := range results {
		model[i] = r
	}
	_, err := l.S.Commit(context.Background(), func(tx *Tx) error {
		tx.Append(l.Conv, KindToolResult, gen, model, nil)
		return nil
	})
	return err
}

// RecordTurnEnd implements wfcore.TurnLog.
func (l *ConversationLog) RecordTurnEnd(gen message.Generation, reason wfcore.ExitReason) error {
	_, err := l.S.Commit(context.Background(), func(tx *Tx) error {
		tx.Append(l.Conv, KindTurnEnd, gen, nil, map[string]any{
			"kind": string(reason.Kind), "code": string(reason.Code),
		})
		return nil
	})
	return err
}
