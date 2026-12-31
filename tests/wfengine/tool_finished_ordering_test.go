package wfengine_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfengine"
	"github.com/crayonlu/wonderful/internal/wftool"
)

type callbackAgentSink struct {
	mu      sync.Mutex
	order   []string
	onEvent func(wfcore.AgentEvent)
}

func (s *callbackAgentSink) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	s.mu.Lock()
	switch ev.(type) {
	case wfcore.ToolStarted:
		s.order = append(s.order, "tool_started")
	case wfcore.ToolFinished:
		s.order = append(s.order, "tool_finished")
	case wfcore.AgentTurnFinished:
		s.order = append(s.order, "turn_finished")
	}
	cb := s.onEvent
	s.mu.Unlock()
	if cb != nil {
		cb(ev)
	}
	return nil
}

func (s *callbackAgentSink) lifecycle() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.order...)
}

type callbackLive struct {
	onToolFinished func(gen message.Generation, call message.ItemToolCall, isError bool)
}

func (callbackLive) RunStarted()                                          {}
func (callbackLive) GenerationStarted(message.Generation)                 {}
func (callbackLive) AssistantDelta(message.Generation, string)            {}
func (callbackLive) AssistantCommitted(message.Generation, string)        {}
func (callbackLive) ToolStarted(message.Generation, message.ItemToolCall) {}
func (callbackLive) TurnEnded(message.Generation, wfcore.ExitReason)      {}
func (l callbackLive) ToolFinished(g message.Generation, c message.ItemToolCall, isErr bool) {
	if l.onToolFinished != nil {
		l.onToolFinished(g, c, isErr)
	}
}

func findToolResultText(msgs []message.Message, id message.ToolCallID) (string, bool, bool) {
	for _, m := range msgs {
		tr, ok := m.(message.ItemToolResult)
		if !ok || tr.ID != id {
			continue
		}
		return textOfContents(tr.Content), tr.IsError, true
	}
	return "", false, false
}

func readToolResultFromDisk(t *testing.T, dbPath string, conv wfdurable.ConversationID, id message.ToolCallID) (string, bool, bool) {
	t.Helper()
	st, err := wfdurable.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("reopen sqlite: %v", err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		_ = st.Close()
		t.Fatalf("reopen durable session: %v", err)
	}
	defer s.Close()
	msgs, err := s.ConversationLog(conv).Messages()
	if err != nil {
		t.Fatalf("read durable messages: %v", err)
	}
	return findToolResultText(msgs, id)
}

// ToolFinished must fire strictly after fillEmptyToolResults and
// cx.Log.RecordToolResults have durably persisted the normalized result to
// disk, so live projection subscribers never race the session log.
func TestToolFinishedSeesNormalizedResultCommittedOnDisk(t *testing.T) {
	for _, useRegistry := range []bool{false, true} {
		name := "direct_tools"
		if useRegistry {
			name = "registry"
		}
		t.Run(name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "session.db")
			st, err := wfdurable.OpenSQLite(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			sess, err := wfdurable.Open(st)
			if err != nil {
				_ = st.Close()
				t.Fatal(err)
			}
			defer sess.Close()

			conv := wfdurable.RootConversationID
			ctx := context.Background()
			if _, err := sess.AppendUser(ctx, conv, "create directory"); err != nil {
				t.Fatal(err)
			}
			log := sess.ConversationLog(conv)

			silent := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
				return &wfcore.ToolResult{Content: ""}, nil
			}}
			p := &fakeProvider{steps: []step{
				{deltas: []wfcore.Delta{call("c1", "mkdir"), {FinishReason: message.StopToolUse}}},
				{deltas: []wfcore.Delta{{Text: "created"}, {FinishReason: message.StopEndTurn}}},
			}}

			wantMarker := "(mkdir completed with no output)"
			agentChecked := false
			liveChecked := false

			as := &callbackAgentSink{onEvent: func(ev wfcore.AgentEvent) {
				tf, ok := ev.(wfcore.ToolFinished)
				if !ok {
					return
				}
				agentChecked = true
				if tf.ID != "c1" || tf.Name != "mkdir" || !tf.OK {
					t.Errorf("unexpected ToolFinished event: %+v", tf)
				}
				msgs, merr := log.Messages()
				if merr != nil {
					t.Errorf("log.Messages() in ToolFinished: %v", merr)
					return
				}
				got, isErr, found := findToolResultText(msgs, "c1")
				if !found {
					t.Errorf("tool result c1 missing from cx.Log during ToolFinished")
				} else if isErr || got != wantMarker {
					t.Errorf("cx.Log tool result = (%q, isErr=%v), want (%q, false)", got, isErr, wantMarker)
				}
				diskGot, diskErr, diskFound := readToolResultFromDisk(t, dbPath, conv, "c1")
				if !diskFound {
					t.Errorf("tool result c1 not yet committed on disk during ToolFinished")
				} else if diskErr || diskGot != wantMarker {
					t.Errorf("on-disk tool result = (%q, isErr=%v), want (%q, false)", diskGot, diskErr, wantMarker)
				}
			}}

			live := callbackLive{onToolFinished: func(_ message.Generation, c message.ItemToolCall, isErr bool) {
				liveChecked = true
				if c.ID != "c1" || isErr {
					t.Errorf("unexpected Live.ToolFinished: id=%s isErr=%v", c.ID, isErr)
				}
				diskGot, diskErr, diskFound := readToolResultFromDisk(t, dbPath, conv, "c1")
				if !diskFound || diskErr || diskGot != wantMarker {
					t.Errorf("on-disk result in Live.ToolFinished = (%q, isErr=%v, found=%v), want (%q, false, true)", diskGot, diskErr, diskFound, wantMarker)
				}
			}}

			opts := wfengine.Options{Provider: p, Events: &sink2{}, AgentSink: as}
			if useRegistry {
				reg := wftool.New(wftool.Options{})
				if err := reg.Register("mkdir", silent); err != nil {
					t.Fatal(err)
				}
				opts.Registry = reg
			} else {
				opts.Tools = map[string]wfcore.Tool{"mkdir": silent}
			}

			eng := wfengine.New(opts)
			out, err := eng.RunTurn(ctx, &wfcore.TurnCtx{
				Chain: "c1", Model: "m", Log: log, Live: live,
			})
			if err != nil {
				t.Fatal(err)
			}
			if out.Reason.Kind != wfcore.ExitStop {
				t.Fatalf("reason = %s, want stop", out.Reason.Kind)
			}
			if !agentChecked {
				t.Fatal("ToolFinished was not emitted to AgentSink")
			}
			if !liveChecked {
				t.Fatal("ToolFinished was not emitted to TurnLive")
			}
			gotOrder := strings.Join(as.lifecycle(), ",")
			if gotOrder != "tool_started,tool_finished,turn_finished" {
				t.Fatalf("event order = %q, want tool_started,tool_finished,turn_finished", gotOrder)
			}
		})
	}
}

// Truncated tool batches must also commit their synthetic WF3006 results to
// cx.Log on disk before emitting ToolFinished.
func TestTruncatedToolFinishedSeesResultCommittedOnDisk(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "truncated.db")
	st, err := wfdurable.OpenSQLite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := wfdurable.Open(st)
	if err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	defer sess.Close()

	conv := wfdurable.RootConversationID
	ctx := context.Background()
	if _, err := sess.AppendUser(ctx, conv, "write huge file"); err != nil {
		t.Fatal(err)
	}
	log := sess.ConversationLog(conv)

	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{
			{ToolCall: &message.ItemToolCall{ID: "c1", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`)}},
			{FinishReason: message.StopLength},
		}},
		{deltas: []wfcore.Delta{{Text: "recovered"}, {FinishReason: message.StopEndTurn}}},
	}}

	checked := false
	as := &callbackAgentSink{onEvent: func(ev wfcore.AgentEvent) {
		tf, ok := ev.(wfcore.ToolFinished)
		if !ok {
			return
		}
		checked = true
		if tf.OK {
			t.Errorf("truncated ToolFinished.OK = true, want false")
		}
		diskGot, diskErr, diskFound := readToolResultFromDisk(t, dbPath, conv, "c1")
		if !diskFound || !diskErr || !strings.Contains(diskGot, "WF3006") {
			t.Errorf("on-disk truncated result = (%q, isErr=%v, found=%v), want WF3006 error", diskGot, diskErr, diskFound)
		}
	}}

	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}, AgentSink: as})
	out, err := eng.RunTurn(ctx, &wfcore.TurnCtx{Chain: "c1", Model: "m", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s, want stop", out.Reason.Kind)
	}
	if !checked {
		t.Fatal("ToolFinished was not emitted for truncated batch")
	}
	gotOrder := strings.Join(as.lifecycle(), ",")
	if gotOrder != "tool_started,tool_finished,turn_finished" {
		t.Fatalf("event order = %q, want tool_started,tool_finished,turn_finished", gotOrder)
	}
}

type failingToolResultLog struct {
	*fakeLog
	err error
}

func (l *failingToolResultLog) RecordToolResults(message.Generation, []message.ItemToolResult) error {
	return l.err
}

// If RecordToolResults fails, ToolFinished must not fire because the result was
// never durably committed.
func TestToolFinishedSkippedWhenRecordToolResultsFails(t *testing.T) {
	okTool := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "done"}, nil
	}}
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{call("c1", "echo"), {FinishReason: message.StopToolUse}}},
	}}
	as := &callbackAgentSink{}
	flog := &failingToolResultLog{
		fakeLog: &fakeLog{msgs: []message.Message{user("u1", "go")}},
		err:     errors.New("disk full"),
	}
	eng := wfengine.New(wfengine.Options{
		Provider: p, Tools: map[string]wfcore.Tool{"echo": okTool}, Events: &sink2{}, AgentSink: as,
	})
	_, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m", Log: flog})
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v, want disk full", err)
	}
	for _, ev := range as.lifecycle() {
		if ev == "tool_finished" {
			t.Fatalf("ToolFinished emitted despite RecordToolResults failure: %v", as.lifecycle())
		}
	}
}
