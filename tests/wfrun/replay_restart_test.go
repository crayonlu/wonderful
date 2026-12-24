package wfrun_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func openHeadlessSession(t *testing.T) (*wfcore.Running, *wfdurable.Session, wfcore.TurnEngine) {
	t.Helper()
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	cx := run.Ctx("session.sqlite")
	sess, ok := wfcore.Get[*wfdurable.Session](cx)
	if !ok {
		run.Shutdown()
		t.Fatal("no durable session")
	}
	eng, ok := wfcore.Get[wfcore.TurnEngine](run.Ctx("engine.default"))
	if !ok {
		run.Shutdown()
		t.Fatal("no engine")
	}
	return run, sess, eng
}

// D1.1: the wire request a restarted session sends (context derived from the
// durable log) is byte-identical to the one an uninterrupted session sends from
// memory. Both go through goai to a real HTTP server, so this compares goai's
// serialized HTTP bodies, not in-memory messages.
func TestResumeAfterRestartWireBytesEqual(t *testing.T) {
	sse := wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(sse), wftestkit.TextStep(sse), wftestkit.TextStep(sse))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conv := wfdurable.RootConversationID
	sys := []byte("system prefix")

	run1, sess1, eng1 := openHeadlessSession(t)
	// Turn 1: user entry in the log, then engine runs and commits the assistant.
	if _, err := sess1.AppendUserMessage(ctx, conv, message.ItemUser{
		ID: "u1", Content: []message.Content{{Type: "text", Text: "first question"}},
	}); err != nil {
		run1.Shutdown()
		t.Fatal(err)
	}
	if _, err := eng1.RunTurn(ctx, &wfcore.TurnCtx{
		SessionID: "d11", Chain: "c1", System: sys, Model: "fake/model", MaxTurns: 2,
		Log: sess1.ConversationLog(conv),
	}); err != nil {
		run1.Shutdown()
		t.Fatal(err)
	}
	// In-memory continuation view right after turn 1, before any restart.
	inMemoryNext, err := sess1.ConversationLog(conv).Messages()
	if err != nil {
		run1.Shutdown()
		t.Fatal(err)
	}
	// Simulate process exit: close graph and session completely.
	run1.Shutdown()
	_ = sess1

	// Restart 1: uninterrupted style (in-memory messages passed, no log reads).
	runA, _, engA := openHeadlessSession(t)
	before := len(p.Bodies())
	if _, err := engA.RunTurn(ctx, &wfcore.TurnCtx{
		SessionID: "d11", Chain: "ca", System: sys, Model: "fake/model", MaxTurns: 2, Messages: inMemoryNext,
	}); err != nil {
		runA.Shutdown()
		t.Fatal(err)
	}
	runA.Shutdown()
	bodiesA := p.Bodies()[before:]

	// Restart 2: durable style (engine derives context from the log).
	runB, sessB, engB := openHeadlessSession(t)
	beforeB := len(p.Bodies())
	if _, err := engB.RunTurn(ctx, &wfcore.TurnCtx{
		SessionID: "d11", Chain: "cb", System: sys, Model: "fake/model", MaxTurns: 2,
		Log: sessB.ConversationLog(conv),
	}); err != nil {
		runB.Shutdown()
		t.Fatal(err)
	}
	runB.Shutdown()
	bodiesB := p.Bodies()[beforeB:]

	if len(bodiesA) == 0 || len(bodiesB) == 0 {
		t.Fatalf("no wire requests recorded: A=%d B=%d", len(bodiesA), len(bodiesB))
	}
	// Only compare the first request of each run (turn 2's prompt).
	if bodiesA[0] != bodiesB[0] {
		var ja, jb any
		_ = json.Unmarshal([]byte(bodiesA[0]), &ja)
		_ = json.Unmarshal([]byte(bodiesB[0]), &jb)
		t.Fatalf("wire request bytes differ after restart:\nmem=%s\nlog=%s", bodiesA[0], bodiesB[0])
	}
}
