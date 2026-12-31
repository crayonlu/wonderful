package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/roster"
)

// TestSinceSeqNonBlockingDuringActiveUncommittedToolCall verifies that
// _com.wonderful/session/since_seq passes wait=false and returns immediately
// (0ms poll) even when a turn is actively RuntimeRunning with an uncommitted
// tool call whose tool_finished frame is already in the hub ring.
func TestSinceSeqNonBlockingDuringActiveUncommittedToolCall(t *testing.T) {
	ws := shortWorkspace(t, "wfsnc")

	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("slow-sh", "run_shell", `{"command":"sleep 1.2; echo done"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("all set", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "nonblock-since", ws)

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("run slow shell")})
	if n := c.waitFor(5*time.Second, func(n map[string]any) bool {
		_, u := sessionUpdateOf(n)
		return u != nil && u["sessionUpdate"] == "tool_call" && u["toolCallId"] == "slow-sh"
	}); n == nil {
		t.Fatal("slow-sh tool_call never started")
	}

	// Publish tool_finished while slow-sh is still executing and uncommitted.
	// With wait=true this would stall for toolResultWait (2s); since_seq must
	// pass wait=false and return immediately.
	h.srv.Hub().PublishAgent(sid, wfcore.ToolFinished{Gen: 1, ID: "slow-sh", Name: "run_shell", OK: true})

	c2 := h.dial(nil)
	start := time.Now()
	raw := c2.mustCall("_com.wonderful/session/since_seq", map[string]any{
		"sessionId": sid, "sinceSeq": 0,
	})
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("since_seq blocked %v on active uncommitted tool call, want non-blocking (< 250ms)", elapsed)
	}
	var resp struct {
		Updates []map[string]any `json:"updates"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode since_seq: %v", err)
	}
	if len(resp.Updates) == 0 {
		t.Fatal("since_seq returned zero updates")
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

// TestLivePumpHonorsContextCancelDuringToolResultWait verifies that closing a
// client connection unblocks startPump immediately while enrichProjectedToolFinished
// is polling for an uncommitted tool result during an active turn.
func TestLivePumpHonorsContextCancelDuringToolResultWait(t *testing.T) {
	ws := shortWorkspace(t, "wfpump")

	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("cancel-sh", "run_shell", `{"command":"sleep 1.5; echo done"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c1 := h.dial(nil)
	sid := h.newSessionAt(c1, "pump-cancel", ws)

	c2 := h.dial(nil)
	c2.mustCall("session/resume", map[string]any{"sessionId": sid})
	if got := h.srv.ActivePumpCount(); got != 2 {
		t.Fatalf("ActivePumpCount = %d, want 2", got)
	}

	resCh := c1.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("slow")})
	if n := c2.waitFor(5*time.Second, func(n map[string]any) bool {
		_, u := sessionUpdateOf(n)
		return u != nil && u["sessionUpdate"] == "tool_call" && u["toolCallId"] == "cancel-sh"
	}); n == nil {
		t.Fatal("c2 never received cancel-sh tool_call")
	}

	// Drive c2's pump into enrichProjectedToolFinished's wait loop while
	// cancel-sh is still running and uncommitted.
	h.srv.Hub().PublishAgent(sid, wfcore.ToolFinished{Gen: 1, ID: "cancel-sh", Name: "run_shell", OK: true})
	time.Sleep(40 * time.Millisecond)

	disconnectStart := time.Now()
	c2.conn.Close()

	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if h.srv.ActivePumpCount() == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := h.srv.ActivePumpCount(); got != 1 {
		t.Fatalf("ActivePumpCount after c2 disconnect = %d (elapsed %v), want 1 (pump must exit on ctx cancel)", got, time.Since(disconnectStart))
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

// TestReplayDiffParityForWriteAndEdit verifies that session/load replay
// prepends ACP diff content blocks on completed write and edit tool_call_update
// frames matching live turns, without duplicating diff blocks.
func TestReplayDiffParityForWriteAndEdit(t *testing.T) {
	ws := shortWorkspace(t, "wfrdiff")

	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("wr-1", "write", `{"path":"note.txt","content":"alpha line\nbeta line\n"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("ed-1", "edit", `{"path":"note.txt","oldText":"beta line","newText":"gamma line"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("updated note", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "replay-diff", ws)
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("write and edit note.txt")})

	wantPath := filepath.Join(ws, "note.txt")
	gotFile, err := os.ReadFile(wantPath)
	if err != nil || string(gotFile) != "alpha line\ngamma line\n" {
		t.Fatalf("file on disk = %q err=%v, want alpha/gamma", gotFile, err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var liveFin map[string]map[string]any
	for time.Now().Before(deadline) {
		liveFin = finalToolUpdates(c.all())
		if len(liveFin) == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(liveFin) != 2 {
		t.Fatalf("live final tool updates = %d, want 2", len(liveFin))
	}

	// Close and reload from disk so replay exercises cold durable history.
	c.mustCall("session/close", map[string]any{"sessionId": sid})
	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": sid})
	replayFin := finalToolUpdates(c2.all())

	for _, id := range []string{"wr-1", "ed-1"} {
		lf, rf := liveFin[id], replayFin[id]
		if lf == nil || rf == nil {
			t.Fatalf("%s missing final tool_call_update: live=%v replay=%v", id, lf != nil, rf != nil)
		}
		if countContentType(lf, "diff") != 1 || countContentType(rf, "diff") != 1 {
			t.Fatalf("%s diff block count mismatch: live=%d replay=%d (replay=%+v)",
				id, countContentType(lf, "diff"), countContentType(rf, "diff"), rf)
		}
		liveItems, _ := lf["content"].([]any)
		replayItems, _ := rf["content"].([]any)
		if len(replayItems) < 2 {
			t.Fatalf("%s replay content = %+v, want diff block + text output block", id, replayItems)
		}
		liveDiff, _ := liveItems[0].(map[string]any)
		replayDiff, _ := replayItems[0].(map[string]any)
		if replayDiff["type"] != "diff" {
			t.Fatalf("%s replay content[0] type = %v, want diff prepended first", id, replayDiff["type"])
		}
		if replayDiff["path"] != wantPath || liveDiff["path"] != wantPath {
			t.Fatalf("%s diff path mismatch: live=%v replay=%v want=%s", id, liveDiff["path"], replayDiff["path"], wantPath)
		}
		if replayDiff["newText"] != liveDiff["newText"] || replayDiff["oldText"] != liveDiff["oldText"] {
			t.Fatalf("%s diff payload mismatch: live=%+v replay=%+v", id, liveDiff, replayDiff)
		}
		if toolContentTextOf(rf) != toolContentTextOf(lf) || toolContentTextOf(rf) == "" {
			t.Fatalf("%s tool output text mismatch: live=%q replay=%q", id, toolContentTextOf(lf), toolContentTextOf(rf))
		}
	}
	// Verify write has explicit null oldText and edit has string oldText.
	wrDiff, _ := replayFin["wr-1"]["content"].([]any)[0].(map[string]any)
	if v, has := wrDiff["oldText"]; !has || v != nil {
		t.Fatalf("write replay diff oldText = %v (present=%v), want explicit null", v, has)
	}
	edDiff, _ := replayFin["ed-1"]["content"].([]any)[0].(map[string]any)
	if edDiff["oldText"] != "beta line" || edDiff["newText"] != "gamma line" {
		t.Fatalf("edit replay diff = %+v, want oldText=beta line newText=gamma line", edDiff)
	}
}

// TestInactiveDiskSessionsCarryPersistedModelIDInRoster verifies that
// ReadDiskInfo and recomputeRoster populate ModelID for non-resident inactive
// sessions from persisted wf.agent and wf.control state across close & restart.
func TestInactiveDiskSessionsCarryPersistedModelIDInRoster(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("hello", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)

	// Session 1: model persisted via a completed turn (wf.agent).
	sidAgent := h.newSession(c, "disk-agent-model")
	c.mustCall("session/prompt", map[string]any{"sessionId": sidAgent, "prompt": promptText("hi")})

	// Session 2: model persisted via model.set control op (wf.control).
	sidControl := h.newSession(c, "disk-control-model")
	if _, perr := opCall(c, sidControl, "model.set", map[string]any{"model": "custom/persisted-model"}); perr != nil {
		t.Fatalf("model.set: %+v", perr)
	}

	// Close both sessions so they become non-resident inactive disk rows.
	c.mustCall("session/close", map[string]any{"sessionId": sidAgent})
	c.mustCall("session/close", map[string]any{"sessionId": sidControl})

	checkInactive := func(srv *app.Server, sid, wantModel string) {
		t.Helper()
		entry, ok := findRosterEntry(t, srv, sid)
		if !ok {
			t.Fatalf("roster missing inactive session %s", sid)
		}
		if entry.Resident || entry.Activity != roster.ActInactive {
			t.Fatalf("session %s = (resident=%v activity=%s), want inactive non-resident", sid, entry.Resident, entry.Activity)
		}
		if entry.ModelID != wantModel {
			t.Fatalf("inactive session %s ModelID = %q, want %q", sid, entry.ModelID, wantModel)
		}
	}

	checkInactive(h.srv, sidAgent, "fake/model")
	checkInactive(h.srv, sidControl, "custom/persisted-model")

	// Also verify ReadDiskInfo directly returns the persisted model.
	if _, _, m, _ := h.srv.Registry().ReadDiskInfo(sidAgent); m != "fake/model" {
		t.Fatalf("ReadDiskInfo(%s) model = %q, want fake/model", sidAgent, m)
	}
	if _, _, m, _ := h.srv.Registry().ReadDiskInfo(sidControl); m != "custom/persisted-model" {
		t.Fatalf("ReadDiskInfo(%s) model = %q, want custom/persisted-model", sidControl, m)
	}

	// Simulate a fresh server restart/reconnect against the same SessionDir.
	srv2, err := app.New(app.Options{
		SessionDir:    h.sessions,
		ConfigPath:    h.cfg,
		DefaultModel:  "fake/model",
		BinaryVersion: "0.1.0",
		Store:         h.store,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Trigger cold disk discovery via recompute (same path as session/list on reconnect).
	srv2.Registry().Close(t.Context(), "nonexistent-trigger")
	checkInactive(srv2, sidAgent, "fake/model")
	checkInactive(srv2, sidControl, "custom/persisted-model")
}
