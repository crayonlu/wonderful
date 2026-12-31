package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

func shortWorkspace(t *testing.T, prefix string) string {
	t.Helper()
	ws, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	return ws
}

func durableLogOf(t *testing.T, h *harness, sid string) *wfdurable.ConversationLog {
	t.Helper()
	drv, ok := h.srv.Registry().Driver(sid)
	if !ok {
		t.Fatalf("session %s driver missing", sid)
	}
	cx := &wfcontrol.ControlCtx{}
	drv.BindControlSeams(cx)
	if cx.Session == nil {
		t.Fatal("control seam did not expose durable session")
	}
	return cx.Session.ConversationLog(wfdurable.RootConversationID)
}

func toolUpdatesByID(notes []map[string]any, kind string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, n := range notes {
		_, u := sessionUpdateOf(n)
		if u == nil || u["sessionUpdate"] != kind {
			continue
		}
		if kind == "tool_call_update" {
			if isAppendToolUpdate(n) {
				continue
			}
			if st, _ := u["status"].(string); st != "completed" && st != "failed" {
				continue
			}
		}
		if id, _ := u["toolCallId"].(string); id != "" {
			out[id] = u
		}
	}
	return out
}

func finalToolUpdates(notes []map[string]any) map[string]map[string]any {
	return toolUpdatesByID(notes, "tool_call_update")
}

func toolCallsByID(notes []map[string]any) map[string]map[string]any {
	return toolUpdatesByID(notes, "tool_call")
}

func countContentType(u map[string]any, typ string) int {
	items, _ := u["content"].([]any)
	n := 0
	for _, it := range items {
		m, _ := it.(map[string]any)
		if m["type"] == typ {
			n++
		}
	}
	return n
}

// TestToolOutputLiveVsReplayParity checks that live tool_call / tool_call_update
// projection, since_seq catch-up, and session/load replay agree on tool kind,
// title, status, and output text without loss or duplication across read, shell,
// and failed tool calls.
func TestToolOutputLiveVsReplayParity(t *testing.T) {
	ws := shortWorkspace(t, "wfpar")
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("parity-read-marker\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("rd-ok", "read", `{"path":"hello.txt"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("sh-ok", "run_shell", `{"command":"echo parity-shell-marker"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("rd-err", "read", `{"path":"missing-file.txt"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("all tools done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "parity", ws)
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("run tools")})

	wantIDs := []string{"rd-ok", "sh-ok", "rd-err"}
	deadline := time.Now().Add(5 * time.Second)
	var liveFin map[string]map[string]any
	for time.Now().Before(deadline) {
		liveFin = finalToolUpdates(c.all())
		if len(liveFin) == len(wantIDs) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	liveCalls := toolCallsByID(c.all())

	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": sid})
	replayCalls := toolCallsByID(c2.all())
	replayFin := finalToolUpdates(c2.all())

	rawSince := c.mustCall("_com.wonderful/session/since_seq", map[string]any{
		"sessionId": sid, "sinceSeq": 0,
	})
	var sinceResp struct {
		Updates []map[string]any `json:"updates"`
	}
	if err := json.Unmarshal(rawSince, &sinceResp); err != nil {
		t.Fatalf("decode since_seq: %v", err)
	}
	sinceNotes := make([]map[string]any, 0, len(sinceResp.Updates))
	for _, u := range sinceResp.Updates {
		sinceNotes = append(sinceNotes, map[string]any{"method": "session/update", "params": u})
	}
	sinceFin := finalToolUpdates(sinceNotes)

	for _, id := range wantIDs {
		lc, rc := liveCalls[id], replayCalls[id]
		if lc == nil || rc == nil {
			t.Fatalf("%s missing tool_call: live=%v replay=%v", id, lc != nil, rc != nil)
		}
		if lc["kind"] != rc["kind"] || lc["title"] != rc["title"] {
			t.Fatalf("%s tool_call mismatch: live=(kind=%v title=%v) replay=(kind=%v title=%v)",
				id, lc["kind"], lc["title"], rc["kind"], rc["title"])
		}
		lf, rf, sf := liveFin[id], replayFin[id], sinceFin[id]
		if lf == nil || rf == nil || sf == nil {
			t.Fatalf("%s missing final tool_call_update: live=%v replay=%v since=%v",
				id, lf != nil, rf != nil, sf != nil)
		}
		if lf["status"] != rf["status"] || sf["status"] != rf["status"] {
			t.Fatalf("%s status mismatch: live=%v since=%v replay=%v",
				id, lf["status"], sf["status"], rf["status"])
		}
		lt, rt, st := toolContentTextOf(lf), toolContentTextOf(rf), toolContentTextOf(sf)
		if lt == "" || lt != rt || st != rt {
			t.Fatalf("%s output mismatch:\n live=%q\n since=%q\n replay=%q", id, lt, st, rt)
		}
	}
	if strings.Count(toolContentTextOf(liveFin["rd-ok"]), "parity-read-marker") != 1 {
		t.Fatalf("read output duplicated or missing: %q", toolContentTextOf(liveFin["rd-ok"]))
	}
	if strings.Count(toolContentTextOf(liveFin["sh-ok"]), "parity-shell-marker") != 1 {
		t.Fatalf("shell output duplicated or missing: %q", toolContentTextOf(liveFin["sh-ok"]))
	}
	if liveFin["rd-err"]["status"] != "failed" {
		t.Fatalf("rd-err status = %v, want failed", liveFin["rd-err"]["status"])
	}
}

// TestUnmatchedToolFinishedDoesNotBlockIdlePumpOrSinceSeq verifies that
// tool_finished frames whose durable ItemToolCall has no committed
// ItemToolResult do not stall the live pump or _com.wonderful/session/since_seq
// for toolResultWait (2s per frame) when no turn is running.
func TestUnmatchedToolFinishedDoesNotBlockIdlePumpOrSinceSeq(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "unmatched-idle")

	log := durableLogOf(t, h, sid)
	orphanIDs := []string{"orphan-1", "orphan-2", "orphan-3"}
	calls := make([]message.ItemToolCall, len(orphanIDs))
	for i, id := range orphanIDs {
		calls[i] = message.ItemToolCall{
			ID: message.ToolCallID(id), Name: "read", Arguments: json.RawMessage(`{"path":"a.txt"}`),
		}
	}
	if err := log.RecordAssistant(1, message.ItemAssistant{}, calls); err != nil {
		t.Fatal(err)
	}

	bus := h.srv.Hub()
	start := time.Now()
	for _, id := range orphanIDs {
		bus.PublishAgent(sid, wfcore.ToolFinished{Gen: 1, ID: message.ToolCallID(id), Name: "read", OK: true})
	}
	bus.PublishAgent(sid, wfcore.TextDelta{Gen: 1, Text: "after-orphans"})

	if n := c.waitFor(1*time.Second, func(n map[string]any) bool {
		return updateKind(n) == "agent_message_chunk" && textOf(n) == "after-orphans"
	}); n == nil {
		t.Fatal("live pump stalled behind unmatched tool_finished frames")
	}
	if elapsed := time.Since(start); elapsed > 750*time.Millisecond {
		t.Fatalf("live pump took %v for 3 unmatched tool_finished frames, want < 750ms", elapsed)
	}

	sinceStart := time.Now()
	raw := c.mustCall("_com.wonderful/session/since_seq", map[string]any{
		"sessionId": sid, "sinceSeq": 0,
	})
	if elapsed := time.Since(sinceStart); elapsed > 750*time.Millisecond {
		t.Fatalf("since_seq took %v for 3 unmatched tool_finished frames, want < 750ms", elapsed)
	}
	var resp struct {
		Updates []map[string]any `json:"updates"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode since_seq: %v", err)
	}
	if len(resp.Updates) < 4 {
		t.Fatalf("since_seq returned %d updates, want >= 4", len(resp.Updates))
	}
}

// TestSupersededOrphanToolCallDoesNotWaitDuringActiveTurn ensures an older
// turn's uncommitted tool call (superseded by KindTurnEnd) does not cause
// since_seq to sleep even while a newer turn is actively RuntimeRunning.
func TestSupersededOrphanToolCallDoesNotWaitDuringActiveTurn(t *testing.T) {
	ws := shortWorkspace(t, "wfsup")

	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("active-sh", "run_shell", `{"command":"echo running; sleep 0.5; echo done"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("finished", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "superseded", ws)

	log := durableLogOf(t, h, sid)
	if err := log.RecordAssistant(1, message.ItemAssistant{}, []message.ItemToolCall{
		{ID: "stale-orphan", Name: "read", Arguments: json.RawMessage(`{"path":"x.txt"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := log.RecordTurnEnd(1, wfcore.ExitReason{Kind: wfcore.ExitInterrupted}); err != nil {
		t.Fatal(err)
	}
	h.srv.Hub().PublishAgent(sid, wfcore.ToolFinished{Gen: 1, ID: "stale-orphan", Name: "read", OK: false})

	// Start a real active turn so drv.State() == RuntimeRunning while calling since_seq.
	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("run slow shell")})
	if n := c.waitFor(5*time.Second, func(n map[string]any) bool {
		_, u := sessionUpdateOf(n)
		return u != nil && u["sessionUpdate"] == "tool_call" && u["toolCallId"] == "active-sh"
	}); n == nil {
		t.Fatal("active-sh tool_call never started")
	}

	c2 := h.dial(nil)
	sinceStart := time.Now()
	c2.mustCall("_com.wonderful/session/since_seq", map[string]any{"sessionId": sid, "sinceSeq": 0})
	if elapsed := time.Since(sinceStart); elapsed > 750*time.Millisecond {
		t.Fatalf("since_seq blocked %v on superseded orphan during active turn, want < 750ms", elapsed)
	}

	select {
	case res := <-resCh:
		if res.err != nil || res.perr != nil {
			t.Fatalf("session/prompt failed: err=%v perr=%+v", res.err, res.perr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("session/prompt never completed")
	}
}

// TestReusedToolCallIDDoesNotReturnStaleOutput verifies that when two turns
// reuse the same toolCallId, the second turn's live tool_call_update receives
// the second turn's output rather than returning the first turn's stale result.
func TestReusedToolCallIDDoesNotReturnStaleOutput(t *testing.T) {
	ws := shortWorkspace(t, "wfreuse")
	if err := os.WriteFile(filepath.Join(ws, "v1.txt"), []byte("turn-one-stale-output\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "v2.txt"), []byte("turn-two-fresh-output\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("same-id", "read", `{"path":"v1.txt"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("turn 1 done", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("same-id", "read", `{"path":"v2.txt"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("turn 2 done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "reused-id", ws)

	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("read v1")})
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("read v2")})

	deadline := time.Now().Add(5 * time.Second)
	var outputs []string
	for time.Now().Before(deadline) {
		outputs = nil
		for _, n := range c.all() {
			_, u := sessionUpdateOf(n)
			if u == nil || u["sessionUpdate"] != "tool_call_update" || u["toolCallId"] != "same-id" {
				continue
			}
			if isAppendToolUpdate(n) {
				continue
			}
			if st, _ := u["status"].(string); st == "completed" || st == "failed" {
				outputs = append(outputs, toolContentTextOf(u))
			}
		}
		if len(outputs) >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(outputs) < 2 {
		t.Fatalf("expected 2 live tool_finished updates for same-id, got %d (%v)", len(outputs), outputs)
	}
	if !strings.Contains(outputs[0], "turn-one-stale-output") {
		t.Fatalf("first live output = %q, want turn-one-stale-output", outputs[0])
	}
	if !strings.Contains(outputs[1], "turn-two-fresh-output") || strings.Contains(outputs[1], "turn-one-stale-output") {
		t.Fatalf("second live output = %q, want turn-two-fresh-output without stale turn-1 text", outputs[1])
	}
}

// TestToolFinishedPreservesExistingDiffAndTerminalContent verifies enrichment
// preserves non-text blocks (terminal/diff) without duplicating diff blocks,
// and attaches write/edit diffs even when a live tool_finished already carries text.
func TestToolFinishedPreservesExistingDiffAndTerminalContent(t *testing.T) {
	ws := shortWorkspace(t, "wfpres")

	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "preserve", ws)

	log := durableLogOf(t, h, sid)
	writeArgs := json.RawMessage(`{"path":"a.txt","content":"hello"}`)
	if err := log.RecordAssistant(1, message.ItemAssistant{}, []message.ItemToolCall{
		{ID: "wr-text", Name: "write", Arguments: writeArgs},
		{ID: "wr-diff", Name: "write", Arguments: writeArgs},
		{ID: "sh-term", Name: "run_shell", Arguments: json.RawMessage(`{"command":"echo ok"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := log.RecordToolResults(1, []message.ItemToolResult{
		{ID: "wr-text", Content: []message.Content{{Type: "text", Text: "durable write"}}},
		{ID: "wr-diff", Content: []message.Content{{Type: "text", Text: "durable diff write"}}},
		{ID: "sh-term", Content: []message.Content{{Type: "text", Text: "shell output"}}},
	}); err != nil {
		t.Fatal(err)
	}

	bus := h.srv.Hub()
	// Case A: custom tool_finished already carries text for a durable write call -> diff must be prepended.
	bus.Publish(sid, "tool_finished", 1, json.RawMessage(
		`{"type":"tool_finished","tool_id":"wr-text","name":"write","ok":true,"text":"inline write ok"}`), false)
	// Case B: tool_finished already carries a diff block without text -> durable text appended, diff not duplicated.
	bus.Publish(sid, "tool_finished", 1, json.RawMessage(
		`{"type":"tool_finished","tool_id":"wr-diff","name":"write","ok":true,"content":[{"type":"diff","path":"/tmp/x.txt","oldText":null,"newText":"hello"}]}`), false)
	// Case C: tool_finished carries a terminal block without text -> terminal preserved + durable text appended.
	bus.Publish(sid, "tool_finished", 1, json.RawMessage(
		`{"type":"tool_finished","tool_id":"sh-term","name":"run_shell","ok":true,"content":[{"type":"terminal","terminalId":"term-9"}]}`), false)

	deadline := time.Now().Add(3 * time.Second)
	var fin map[string]map[string]any
	for time.Now().Before(deadline) {
		fin = finalToolUpdates(c.all())
		if len(fin) == 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(fin) != 3 {
		t.Fatalf("got %d enriched updates, want 3", len(fin))
	}

	if countContentType(fin["wr-text"], "diff") != 1 || toolContentTextOf(fin["wr-text"]) != "inline write ok" {
		t.Fatalf("wr-text = %+v, want 1 diff + inline write ok", fin["wr-text"])
	}
	if countContentType(fin["wr-diff"], "diff") != 1 || toolContentTextOf(fin["wr-diff"]) != "durable diff write" {
		t.Fatalf("wr-diff = %+v, want 1 diff (no duplicate) + durable diff write", fin["wr-diff"])
	}
	if countContentType(fin["sh-term"], "terminal") != 1 || toolContentTextOf(fin["sh-term"]) != "shell output" {
		t.Fatalf("sh-term = %+v, want 1 terminal + shell output", fin["sh-term"])
	}
}
