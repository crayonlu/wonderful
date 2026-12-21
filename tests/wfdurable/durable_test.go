package wfdurable_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

func openStore(t *testing.T, kind string) (wfdurable.Storage, func()) {
	t.Helper()
	if kind == "memory" {
		return wfdurable.NewMemory(), func() {}
	}
	path := filepath.Join(t.TempDir(), "session.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	return st, func() { st.Close() }
}

func mustCommit(t *testing.T, s *wfdurable.Session, fn func(*wfdurable.Tx) error) {
	t.Helper()
	if _, err := s.Commit(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

func ctxJSON(t *testing.T, s *wfdurable.Session) string {
	t.Helper()
	msgs, err := s.Context(wfdurable.RootConversationID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSQLiteReopenPreservesContextAndDocs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 1, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "persist me"}}, Gen: 1,
		}}, nil)
		return tx.PutDocument(conv, "wf.agent", 1, wfdurable.AgentState{Model: "m1", Effort: "high"})
	})
	want := ctxJSON(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	s2, err := wfdurable.Open(st2)
	if err != nil {
		t.Fatal(err)
	}
	if got := ctxJSON(t, s2); got != want {
		t.Fatalf("context drift:\n got %s\nwant %s", got, want)
	}
	agent := s2.Agent(conv)
	if agent.Model != "m1" || agent.Effort != "high" {
		t.Fatalf("agent = %+v", agent)
	}
}

func TestContextSynthesizesMissingResultAndReset(t *testing.T) {
	st := wfdurable.NewMemory()
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 1, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "go"}}, Gen: 1,
		}}, nil)
		tx.Append(conv, wfdurable.KindAssistant, 1, []message.Message{
			message.ItemAssistant{Gen: 1},
			message.ItemToolCall{ID: "c1", Name: "read", Arguments: json.RawMessage(`{}`), Gen: 1},
		}, nil)
		return nil
	})
	msgs, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	var sawResult bool
	for _, m := range msgs {
		if r, ok := m.(message.ItemToolResult); ok && r.ID == "c1" && r.IsError {
			sawResult = true
		}
	}
	if !sawResult {
		t.Fatal("missing tool result was not synthesized")
	}

	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 2, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "again"}}, Gen: 2,
		}}, nil)
		return nil
	})
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindReset, 2, nil, nil)
		return nil
	})
	msgs, err = s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 0 {
		t.Fatalf("reset should clear context, got %d messages", len(msgs))
	}
}

func TestRecoverClosesInterruptedTurnIdempotently(t *testing.T) {
	st := wfdurable.NewMemory()
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 1, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "go"}}, Gen: 1,
		}}, nil)
		tx.Append(conv, wfdurable.KindAssistant, 1, []message.Message{
			message.ItemAssistant{Gen: 1},
			message.ItemToolCall{ID: "c1", Name: "read", Arguments: json.RawMessage(`{}`), Gen: 1},
		}, nil)
		return nil
	})
	n, err := s.Recover(context.Background(), conv)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("recovered %d missing results, want 1", n)
	}
	entries := s.Entries(conv)
	if entries[len(entries)-1].Kind != wfdurable.KindTurnEnd {
		t.Fatalf("last entry = %s, want turn_end", entries[len(entries)-1].Kind)
	}
	before := len(entries)
	if _, err := s.Recover(context.Background(), conv); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Entries(conv)); got != before {
		t.Fatalf("recover not idempotent: %d -> %d entries", before, got)
	}
	msgs, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	var recovered bool
	for _, m := range msgs {
		if r, ok := m.(message.ItemToolResult); ok && r.ID == "c1" && r.IsError {
			recovered = true
		}
	}
	if !recovered {
		t.Fatal("recovered result missing from context")
	}
}

func TestSubmissionRequestIDIdempotent(t *testing.T) {
	st := wfdurable.NewMemory()
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	var first wfdurable.SubmissionID
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		id, created := tx.Admit(conv, "req-1", "input", "hello")
		if !created {
			t.Fatal("first admit should create")
		}
		first = id
		return nil
	})
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		id, created := tx.Admit(conv, "req-1", "input", "hello")
		if created || id != first {
			t.Fatalf("duplicate admit = %v %v, want existing %v", id, created, first)
		}
		return nil
	})
	if got := len(s.Submissions()); got != 1 {
		t.Fatalf("submissions = %d, want 1", got)
	}
}

// fake provider: first step calls a tool, second answers.
type fakeProvider struct {
	steps   [][]wfcore.Delta
	reqs    []*wfcore.Request
	derived [][]message.Message
	calls   int
	snap    func() []message.Message
}

func (p *fakeProvider) Stream(_ context.Context, req *wfcore.Request) (wfcore.Stream, error) {
	p.reqs = append(p.reqs, req)
	if p.snap != nil {
		p.derived = append(p.derived, p.snap())
	}
	i := p.calls
	p.calls++
	if i >= len(p.steps) {
		i = len(p.steps) - 1
	}
	return &fakeStream{deltas: p.steps[i]}, nil
}

type fakeStream struct{ deltas []wfcore.Delta }

func (s *fakeStream) Next() (wfcore.Delta, bool, error) {
	if len(s.deltas) == 0 {
		return wfcore.Delta{}, false, nil
	}
	d := s.deltas[0]
	s.deltas = s.deltas[1:]
	return d, true, nil
}

type fakeTool struct{ out string }

func (fakeTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (fakeTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (fakeTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (fakeTool) IsReadOnly() bool                          { return true }
func (fakeTool) RequiresUserInteraction() bool             { return false }
func (t fakeTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Content: t.out}, nil
}

func TestEngineCommitBeforeContinue(t *testing.T) {
	store := wfdurable.NewMemory()
	s, err := wfdurable.Open(store)
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	if _, err := s.AppendUser(context.Background(), conv, "run the tool"); err != nil {
		t.Fatal(err)
	}
	call := message.ItemToolCall{ID: "c1", Name: "read", Arguments: json.RawMessage(`{}`)}
	prov := &fakeProvider{steps: [][]wfcore.Delta{
		{{ToolCall: &call, FinishReason: message.StopToolUse}},
		{{Text: "done", FinishReason: message.StopEndTurn}},
	}}
	prov.snap = func() []message.Message {
		msgs, err := s.Context(conv)
		if err != nil {
			t.Fatal(err)
		}
		return msgs
	}
	eng := wfengine.New(wfengine.Options{
		Provider: prov,
		Tools:    map[string]wfcore.Tool{"read": fakeTool{out: "file"}},
	})
	log := &wfdurable.ConversationLog{S: s, Conv: conv}
	cx := &wfcore.TurnCtx{Chain: "c", Model: "m1", Effort: "high", MaxTurns: 4, Log: log}
	if _, err := eng.RunTurn(context.Background(), cx); err != nil {
		t.Fatal(err)
	}
	if prov.calls != 2 {
		t.Fatalf("provider calls = %d, want 2", prov.calls)
	}
	if len(prov.reqs) != 2 || prov.reqs[0].ReasoningEffort != "high" {
		t.Fatalf("effort not forwarded: %+v", prov.reqs[0])
	}
	for i := range prov.reqs {
		a, _ := json.Marshal(prov.reqs[i].Messages)
		b, _ := json.Marshal(prov.derived[i])
		if string(a) != string(b) {
			t.Fatalf("request %d differs from committed context:\nreq %s\nctx %s", i, a, b)
		}
	}
	entries := s.Entries(conv)
	want := []string{
		wfdurable.KindUser, wfdurable.KindAssistant, wfdurable.KindToolResult,
		wfdurable.KindAssistant, wfdurable.KindTurnEnd,
	}
	if len(entries) != len(want) {
		t.Fatalf("entries = %d, want %d: %+v", len(entries), len(want), entries)
	}
	for i, k := range want {
		if entries[i].Kind != k {
			t.Fatalf("entry %d = %s, want %s", i, entries[i].Kind, k)
		}
	}
	msgs, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	last, ok := msgs[len(msgs)-1].(message.ItemAssistant)
	if !ok {
		t.Fatalf("last message = %T", msgs[len(msgs)-1])
	}
	var text string
	for _, b := range last.Content {
		text += b.Text
	}
	if text != "done" {
		t.Fatalf("answer = %q", text)
	}
}
