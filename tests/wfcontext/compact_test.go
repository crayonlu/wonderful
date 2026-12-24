package wfcontext_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontext"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

func testConfig() wfcontext.Config {
	c := wfcontext.DefaultConfig()
	c.WindowTokens = 8_000
	c.CompactRatio = 0.5
	c.TailKeep = 1_000
	c.ReserveTokens = 500
	c.PruneProtectToken = 500
	c.PruneProtectTurns = 1
	c.PruneMinReclaim = 10
	c.PruneBatch = 100_000
	c.MaxSummaryTokens = 256
	c.SummaryTimeoutSecs = 5
	return c
}

// history builds turns of user/assistant/call/result/assistant with a tool
// result of `lines` lines.
func history(turns, lines int) []message.Message {
	var out []message.Message
	for i := range turns {
		id := fmt.Sprintf("u%d", i)
		out = append(out,
			message.ItemUser{ID: message.MessageID(id), Gen: 1, Content: []message.Content{{Type: "text", Text: "task " + id}}},
			message.ItemAssistant{ID: message.MessageID("a" + id), Gen: 1, Stop: message.StopToolUse, Content: []message.AssistantBlock{{Type: "text", Text: "working " + id}}},
			message.ItemToolCall{ID: message.ToolCallID("c" + id), Name: "read", Arguments: json.RawMessage(`{"path":"f.txt"}`), Gen: 1},
			message.ItemToolResult{ID: message.ToolCallID("c" + id), Gen: 1, Content: []message.Content{{Type: "text", Text: strings.Repeat("observation "+id+"\n", lines)}}},
			message.ItemAssistant{ID: message.MessageID("b" + id), Gen: 1, Stop: message.StopEndTurn, Content: []message.AssistantBlock{{Type: "text", Text: "done " + id}}},
		)
	}
	return out
}

type fakeSum struct {
	mu    sync.Mutex
	calls int
	fn    func(msgs []message.Message, call int) (wfcontext.SummaryOut, error)
}

func (f *fakeSum) Summarize(_ context.Context, msgs []message.Message, _ string) (wfcontext.SummaryOut, error) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(msgs, n)
	}
	return ok(), nil
}

func (f *fakeSum) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func ok() wfcontext.SummaryOut {
	return wfcontext.SummaryOut{Text: "## Goal\n\nsummarised", Stop: message.StopEndTurn}
}

func errCode(err error) wfcore.WFCode { return wfcore.CodeOf(err) }

// AC-1: the cut point never splits a call from its result, for any history.
func TestCutPointNeverSplitsToolPair(t *testing.T) {
	meter := wfcontext.Estimator{}
	cfg := testConfig()
	for _, turns := range []int{3, 5, 9} {
		for _, lines := range []int{10, 40, 160} {
			msgs := history(turns, lines)
			plan, err := wfcontext.BuildPlan(msgs, meter, cfg)
			if err != nil {
				t.Fatalf("turns=%d lines=%d: %v", turns, lines, err)
			}
			assertNoOrphans(t, plan.Prefix)
			if len(plan.Tail) == 0 {
				t.Fatalf("turns=%d lines=%d: empty tail", turns, lines)
			}
			switch plan.Tail[0].(type) {
			case message.ItemUser, message.ItemAssistant:
			default:
				t.Fatalf("turns=%d lines=%d: tail starts with %T", turns, lines, plan.Tail[0])
			}
			if plan.Head == nil || plan.Head.ID != msgs[0].(message.ItemUser).ID {
				t.Fatal("head not preserved")
			}
		}
	}
}

func assertNoOrphans(t *testing.T, prefix []message.Message) {
	t.Helper()
	calls := map[message.ToolCallID]bool{}
	for _, m := range prefix {
		if c, ok := m.(message.ItemToolCall); ok {
			calls[c.ID] = true
		}
	}
	for _, m := range prefix {
		if r, ok := m.(message.ItemToolResult); ok {
			delete(calls, r.ID)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("prefix orphans %d tool calls", len(calls))
	}
}

// AC-2: the compacted view keeps the head user message, then the summary, then
// the verbatim tail, and never mutates the input.
func TestApplyKeepsHeadSummaryTail(t *testing.T) {
	msgs := history(6, 260)
	plan, err := wfcontext.BuildPlan(msgs, wfcontext.Estimator{}, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	view := wfcontext.ApplyPlan(plan, "## Goal\n\nx", "<runtime-state/>")
	if len(view) < 3 {
		t.Fatalf("view = %d items", len(view))
	}
	if !reflect.DeepEqual(view[0], msgs[0]) {
		t.Fatal("head changed")
	}
	if _, ok := view[1].(message.ItemSummary); !ok {
		t.Fatalf("second item is %T, want summary", view[1])
	}
	tail := view[len(view)-len(plan.Tail):]
	for i := range tail {
		if !reflect.DeepEqual(tail[i], plan.Tail[i]) {
			t.Fatalf("tail %d changed", i)
		}
	}
	if len(msgs) != 6*5 {
		t.Fatalf("input mutated: %d items", len(msgs))
	}
}

// A compaction produces a durable event with a smaller view.
func TestCompactProducesEvent(t *testing.T) {
	cfg := testConfig()
	c := wfcontext.New(cfg, wfcontext.Estimator{}, &fakeSum{})
	out, err := c.Compact(context.Background(), history(6, 260))
	if err != nil {
		t.Fatal(err)
	}
	if out == nil || out.Event == nil {
		t.Fatalf("no event: %+v", out)
	}
	ev := out.Event
	if ev.TokensAfter >= ev.TokensBefore {
		t.Fatalf("tokens %d -> %d", ev.TokensBefore, ev.TokensAfter)
	}
	if ev.TokensAfter > cfg.WindowTokens {
		t.Fatalf("after %d over window", ev.TokensAfter)
	}
	if ev.FirstKept <= 0 || ev.Summary == "" || ev.Mode != "summary" || ev.Level != 1 {
		t.Fatalf("event = %+v", ev)
	}
	if !strings.Contains(ev.RuntimeState, "tokens_before") {
		t.Fatalf("runtime state = %q", ev.RuntimeState)
	}
}

// Below the trigger nothing happens.
func TestCompactNoopBelowThreshold(t *testing.T) {
	c := wfcontext.New(testConfig(), wfcontext.Estimator{}, &fakeSum{})
	out, err := c.Compact(context.Background(), history(1, 8))
	if err != nil || out != nil {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// Regression: the trigger must use the provider-visible occupancy (system +
// tool schemas + messages). A message-only estimate stays under the trigger
// forever when the fixed overhead dominates a small window.
func TestTriggerUsesProjectedOccupancy(t *testing.T) {
	cfg := testConfig()
	msgs := history(8, 60)
	c := wfcontext.New(cfg, wfcontext.Estimator{}, &fakeSum{})
	if out, err := c.Compact(context.Background(), msgs); err != nil || out != nil {
		t.Fatalf("without projection: out=%+v err=%v (want no compaction)", out, err)
	}
	c.SetProjection(func([]message.Message) (int, bool) { return cfg.WindowTokens, true })
	out, err := c.Compact(context.Background(), msgs)
	if err != nil {
		t.Fatal(err)
	}
	if out == nil || out.Event == nil {
		t.Fatalf("projection ignored: %+v", out)
	}
}

// AC-4: a truncated summary is rejected and no compaction event is produced.
func TestSummaryLengthIsRejected(t *testing.T) {
	sum := &fakeSum{fn: func([]message.Message, int) (wfcontext.SummaryOut, error) {
		return wfcontext.SummaryOut{Stop: message.StopLength}, &wfcore.WFError{Code: wfcore.WF4202, Op: "summary_truncated", Msg: "length"}
	}}
	c := wfcontext.New(testConfig(), wfcontext.Estimator{}, sum)
	out, err := c.Compact(context.Background(), history(6, 260))
	if err == nil || errCode(err) != wfcore.WF4202 {
		t.Fatalf("err = %v, want WF4202", err)
	}
	if out != nil && out.Event != nil {
		t.Fatalf("a truncated summary must not be committed: %+v", out.Event)
	}
	if sum.count() != 1 {
		t.Fatalf("length must not be retried: calls = %d", sum.count())
	}
}

// AC-3: each ladder level is selected by the injected failure.
func TestLadderLevels(t *testing.T) {
	transient := func() error { return errors.New("connection reset by peer") }
	tooLong := func() error {
		return &wfcore.WFError{Code: wfcore.WF4201, Op: "too_long", Msg: "input too long"}
	}
	always := func([]message.Message, int) (wfcontext.SummaryOut, error) { return wfcontext.SummaryOut{}, tooLong() }

	cases := []struct {
		name  string
		fn    func(msgs []message.Message, call int) (wfcontext.SummaryOut, error)
		level int
	}{
		{
			name: "level1_transient_then_ok",
			fn: func(_ []message.Message, call int) (wfcontext.SummaryOut, error) {
				if call == 1 {
					return wfcontext.SummaryOut{}, transient()
				}
				return ok(), nil
			},
			level: 1,
		},
		{
			name: "level2_trimmed_input",
			fn: func(msgs []message.Message, _ int) (wfcontext.SummaryOut, error) {
				if strings.Contains(wfcontext.RenderTranscript(msgs), "lines elided") {
					return ok(), nil
				}
				return wfcontext.SummaryOut{}, tooLong()
			},
			level: 2,
		},
		{
			name: "level3_dropped_oldest",
			fn: func(msgs []message.Message, _ int) (wfcontext.SummaryOut, error) {
				if len(msgs) < 20 {
					return ok(), nil
				}
				return wfcontext.SummaryOut{}, tooLong()
			},
			level: 3,
		},
		{
			name: "level4_scaled_bodies",
			fn: func(msgs []message.Message, _ int) (wfcontext.SummaryOut, error) {
				if strings.Contains(wfcontext.RenderTranscript(msgs), "bytes elided") {
					return ok(), nil
				}
				return wfcontext.SummaryOut{}, tooLong()
			},
			level: 4,
		},
		{
			name:  "level5_extractive",
			fn:    always,
			level: 5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := wfcontext.New(testConfig(), wfcontext.Estimator{}, &fakeSum{fn: tc.fn})
			out, err := c.Compact(context.Background(), history(8, 260))
			if err != nil {
				t.Fatal(err)
			}
			if out == nil || out.Event == nil {
				t.Fatalf("no event: %+v", out)
			}
			if out.Event.Level != tc.level || out.Event.Mode != "summary" {
				t.Fatalf("level/mode = %d/%s, want %d/summary", out.Event.Level, out.Event.Mode, tc.level)
			}
		})
	}

	t.Run("level6_prune_only", func(t *testing.T) {
		cfg := testConfig()
		cfg.DisableExtractive = true
		c := wfcontext.New(cfg, wfcontext.Estimator{}, &fakeSum{fn: always})
		out, err := c.Compact(context.Background(), history(8, 260))
		if err != nil {
			t.Fatal(err)
		}
		if out == nil || out.Event != nil {
			t.Fatalf("level 6 must not commit a compaction: %+v", out)
		}
		if len(out.Messages) == 0 {
			t.Fatal("level 6 must return the pruned view")
		}
	})
}

// AC-5: a precomputed summary is reused without a second model call.
func TestPrecomputeSkipsSummaryCall(t *testing.T) {
	cfg := testConfig()
	cfg.Precompute = true
	cfg.PrecomputeLeadToken = 10_000
	sum := &fakeSum{}
	c := wfcontext.New(cfg, wfcontext.Estimator{}, sum)
	msgs := history(6, 260)
	if err := c.Precompute(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}
	first := sum.count()
	if first == 0 {
		t.Fatal("precompute did not call the summariser")
	}
	out, err := c.Compact(context.Background(), msgs)
	if err != nil {
		t.Fatal(err)
	}
	if out == nil || out.Event == nil {
		t.Fatalf("no event after precompute: %+v", out)
	}
	if sum.count() != first {
		t.Fatalf("cache hit still called the model: %d -> %d", first, sum.count())
	}
}

// AC-8: three consecutive failures stop automatic compaction.
func TestBreakerTripsAfterThreeFailures(t *testing.T) {
	cfg := testConfig()
	cfg.DisableExtractive = true
	cfg.PruneMinReclaim = 1_000_000 // nothing prunable -> level 6 errors
	sum := &fakeSum{fn: func([]message.Message, int) (wfcontext.SummaryOut, error) {
		return wfcontext.SummaryOut{}, errors.New("connection reset")
	}}
	c := wfcontext.New(cfg, wfcontext.Estimator{}, sum)
	msgs := history(6, 260)
	for i := 0; i < 3; i++ {
		if _, err := c.Compact(context.Background(), msgs); err == nil {
			t.Fatalf("attempt %d should fail", i)
		}
	}
	before := sum.count()
	out, err := c.Compact(context.Background(), msgs)
	if err != nil || out != nil {
		t.Fatalf("breaker did not stop compaction: out=%+v err=%v", out, err)
	}
	if sum.count() != before {
		t.Fatal("breaker still called the model")
	}
}

// AC-7: a cancelled summary leaves no event.
func TestCancelLeavesNoEvent(t *testing.T) {
	sum := &fakeSum{fn: func(_ []message.Message, _ int) (wfcontext.SummaryOut, error) {
		return wfcontext.SummaryOut{}, context.Canceled
	}}
	c := wfcontext.New(testConfig(), wfcontext.Estimator{}, sum)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := c.Compact(ctx, history(6, 260))
	if err == nil {
		t.Fatal("cancelled compaction must return an error")
	}
	if out != nil && out.Event != nil {
		t.Fatalf("cancelled compaction produced an event")
	}
}

// AC-9: the same history yields the same event (golden replay).
func TestCompactionIsDeterministic(t *testing.T) {
	msgs := history(6, 260)
	run := func() []byte {
		c := wfcontext.New(testConfig(), wfcontext.Estimator{}, &fakeSum{})
		out, err := c.Compact(context.Background(), msgs)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(out.Event)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	a, b := run(), run()
	if string(a) != string(b) {
		t.Fatalf("events differ:\n%s\n%s", a, b)
	}
}

// tail_keep is clamped so compaction cannot immediately repeat.
func TestTailKeepClamped(t *testing.T) {
	cfg := wfcontext.DefaultConfig()
	cfg.WindowTokens = 10_000
	cfg.CompactRatio = 0.5
	cfg.TailKeep = 9_000
	c := wfcontext.New(cfg, nil, nil)
	if got := c.Config().TailKeep; got != 2_500 {
		t.Fatalf("tail keep = %d, want 2500", got)
	}
}

type fakeSpiller struct {
	calls int
	body  string
}

func (f *fakeSpiller) Spill(_ context.Context, _ string, content string) (string, bool) {
	f.calls++
	f.body = content
	return "[spilled: " + fmt.Sprint(len(content)) + " bytes; head/tail view; recall token t1]", true
}

// L0: an oversized tool result is replaced by the bounded view before planning,
// and the original bytes are still available to the spiller.
func TestSpillOversizedResults(t *testing.T) {
	cfg := testConfig()
	cfg.SpillBytes = 200
	sp := &fakeSpiller{}
	c := wfcontext.New(cfg, wfcontext.Estimator{}, &fakeSum{})
	c.SetSpiller(sp)
	msgs := history(6, 260)
	spilled := c.SpillResults(context.Background(), msgs)
	if sp.calls == 0 || !strings.Contains(sp.body, "observation") {
		t.Fatalf("spiller did not see the original body (calls=%d)", sp.calls)
	}
	text := wfcontext.RenderTranscript(spilled)
	if strings.Contains(text, "observation") {
		t.Fatal("spilled body still in the view")
	}
	if !strings.Contains(text, "spilled:") {
		t.Fatal("view lost the spill marker")
	}
	if !strings.Contains(wfcontext.RenderTranscript(msgs), "observation") {
		t.Fatal("SpillResults mutated the input")
	}
}
