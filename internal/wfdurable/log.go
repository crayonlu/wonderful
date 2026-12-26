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
		tx.Append(l.Conv, KindAssistant, gen, l.S.redactMessages(model), nil)
		return nil
	})
	return err
}

// RecordToolResults implements wfcore.TurnLog.
func (l *ConversationLog) RecordToolResults(gen message.Generation, results []message.ItemToolResult) error {
	return l.RecordToolResultsWithFollowUps(gen, results, nil)
}

// RecordToolResultsWithFollowUps implements wfcore.FollowUpLogger. Follow-up
// messages ride in the same durable entry as the results, so the next request
// replayed from the log is byte-identical to the live one.
func (l *ConversationLog) RecordToolResultsWithFollowUps(gen message.Generation, results []message.ItemToolResult, followUps []message.Message) error {
	if len(results) == 0 && len(followUps) == 0 {
		return nil
	}
	model := make([]message.Message, 0, len(results)+len(followUps))
	for _, r := range results {
		model = append(model, r)
	}
	model = append(model, followUps...)
	_, err := l.S.Commit(context.Background(), func(tx *Tx) error {
		tx.Append(l.Conv, KindToolResult, gen, l.S.redactMessages(model), nil)
		return nil
	})
	return err
}

// RecordCompaction implements wfcore.TurnLog. first_kept is the Seq of the
// first entry that survives; the projection drops everything before it except
// the first user message.
func (l *ConversationLog) RecordCompaction(gen message.Generation, ev wfcore.CompactionEvent) error {
	firstSeq, ok := l.firstKeptSeq(ev.FirstKept)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF7003, Op: "compaction_boundary",
			Msg: "compaction first_kept has no durable entry"}
	}
	// The summary is model-produced, so it can quote a secret the user pasted.
	// It lands in the same database as everything else and is therefore
	// redacted on the way in, exactly like assistant text and tool arguments.
	details := make(map[string]any, len(ev.Details))
	for k, v := range ev.Details {
		if str, ok := v.(string); ok {
			v = l.S.redact(str)
		}
		details[k] = v
	}
	_, err := l.S.Commit(context.Background(), func(tx *Tx) error {
		tx.Append(l.Conv, KindCompaction, gen, nil, map[string]any{
			"summary": l.S.redact(ev.Summary), "runtime_state": l.S.redact(ev.RuntimeState),
			"first_kept": uint64(firstSeq), "tokens_before": ev.TokensBefore,
			"tokens_after": ev.TokensAfter, "trigger": ev.Trigger, "mode": ev.Mode,
			"level": ev.Level, "details": details,
		})
		return nil
	})
	return err
}

// firstKeptSeq maps an engine message index to the Seq of the durable entry it
// starts. It flattens the same view Context() uses (including any prior
// compaction head/summary and runtime-context deduplication), so the index is
// exact even on repeated compactions.
func (l *ConversationLog) firstKeptSeq(index int) (Seq, bool) {
	entries := applyRewind(l.S.Entries(l.Conv))
	entries, head, summary := applyCompaction(entries)
	_, seqs := flatWithSeqs(entries, head, summary)
	if index < 0 || index >= len(seqs) || seqs[index] == 0 {
		return 0, false
	}
	return seqs[index], true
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

// RecordUser persists an injected user message on the log's conversation so a
// nudge is part of the durable transcript (replay == sent).
func (l *ConversationLog) RecordUser(m message.ItemUser) error {
	_, err := l.S.Commit(context.Background(), func(tx *Tx) error {
		tx.Append(l.Conv, KindUser, m.Gen, l.S.redactMessages([]message.Message{m}), nil)
		return nil
	})
	return err
}
