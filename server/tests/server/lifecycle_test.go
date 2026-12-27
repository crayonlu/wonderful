package server_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/proto"
)

// TestSessionNewRequiresAbsoluteExistingCwd covers the session/new contract:
// cwd must be an absolute existing directory and each session keeps its own
// workspace root (0813 AC-1).
func TestSessionNewRequiresAbsoluteExistingCwd(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)

	for _, cwd := range []string{"", "relative/dir", "/definitely/does/not/exist/wf-0813"} {
		_, perr := c.call("session/new", map[string]any{"cwd": cwd})
		if perr == nil {
			t.Fatalf("session/new accepted invalid cwd %q", cwd)
		}
		if perr.Data.Code != "WF4100" {
			t.Errorf("session/new cwd=%q code=%q, want WF4100", cwd, perr.Data.Code)
		}
	}

	ws1 := mustAbs(t)
	ws2 := mustAbs(t)
	sid1 := h.newSessionAt(c, "cwd-one", ws1)
	sid2 := h.newSessionAt(c, "cwd-two", ws2)

	e1, ok := findRosterEntry(t, h.srv, sid1)
	if !ok || e1.Cwd != ws1 {
		t.Fatalf("session %s roster cwd = %q, want %q", sid1, e1.Cwd, ws1)
	}
	e2, ok := findRosterEntry(t, h.srv, sid2)
	if !ok || e2.Cwd != ws2 {
		t.Fatalf("session %s roster cwd = %q, want %q", sid2, e2.Cwd, ws2)
	}
	if e1.Cwd == e2.Cwd {
		t.Fatalf("two sessions share a workspace root %q", e1.Cwd)
	}
}

// newSessionAt creates a session with an explicit cwd.
func (h *harness) newSessionAt(c *client, name, cwd string) string {
	h.t.Helper()
	res := c.mustCall("session/new", map[string]any{"cwd": cwd, "_meta": map[string]any{"title": name}})
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &out); err != nil || out.SessionID == "" {
		h.t.Fatalf("session/new response %s", res)
	}
	return out.SessionID
}

// TestLoadReplaysBeforeResponseResumeDoesNot asserts that session/load sends
// every history frame before it answers, while session/resume never replays
// history (0813 AC-2).
func TestLoadReplaysBeforeResponseResumeDoesNot(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("hello from history", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c1 := h.dial(nil)
	sid := h.newSession(c1, "replay")
	c1.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("hi")})

	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	if got := c2.count(replayChunk); got == 0 {
		t.Fatalf("session/load answered before replaying history (replay chunks = %d)", got)
	}
	found := false
	for _, n := range c2.all() {
		if replayChunk(n) && strings.Contains(textOf(n), "hello from history") {
			found = true
		}
	}
	if !found {
		t.Fatalf("replay carried no assistant text; frames = %v", c2.all())
	}

	c3 := h.dial(nil)
	c3.mustCall("session/resume", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	if got := c3.count(replayChunk); got != 0 {
		t.Fatalf("session/resume replayed %d frames, want 0", got)
	}
}

// TestConcurrentLoadCreatesSingleRuntime loads one cold session from ten
// clients at once: only one runtime may be constructed and session/close is
// idempotent (0813 AC-3).
func TestConcurrentLoadCreatesSingleRuntime(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c0 := h.dial(nil)
	sid := h.newSession(c0, "single")
	before := h.srv.Registry().CreatedTotal()
	if before != 1 {
		t.Fatalf("CreatedTotal after session/new = %d, want 1", before)
	}

	// Close twice: idempotent, unknown ids are fine too.
	c0.mustCall("session/close", map[string]any{"sessionId": sid})
	c0.mustCall("session/close", map[string]any{"sessionId": sid})
	if got := h.srv.Registry().ActiveCount(); got != 0 {
		t.Fatalf("resident sessions after close = %d, want 0", got)
	}

	clients := make([]*client, 10)
	for i := range clients {
		clients[i] = h.dial(nil)
	}
	var wg sync.WaitGroup
	errs := make(chan *proto.Error, len(clients))
	for _, cl := range clients {
		wg.Add(1)
		go func(cl *client) {
			defer wg.Done()
			_, perr := cl.call("session/load", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
			errs <- perr
		}(cl)
	}
	wg.Wait()
	close(errs)
	for perr := range errs {
		if perr != nil {
			t.Fatalf("concurrent session/load failed: %+v", perr)
		}
	}
	if got := h.srv.Registry().CreatedTotal() - before; got != 1 {
		t.Fatalf("concurrent loads constructed %d runtimes, want 1", got)
	}
}

// TestClientDisconnectDoesNotCancelTurnAndResumeRecovers drops the client
// while a turn is streaming; the turn must finish, and a reconnecting client
// must recover the full output through since_seq (0813 AC-4).
func TestClientDisconnectDoesNotCancelTurnAndResumeRecovers(t *testing.T) {
	slow := wftestkit.SSEOpenAITextChunks([]string{"slow ", "answer"}, "stop",
		&wftestkit.Usage{Input: 5, Output: 2, Total: 7})
	delay := 300
	p := wftestkit.StartFakeProvider(t, wftestkit.Step{Fixture: &slow, ChunkDelayMS: &delay})
	h := newHarness(t, p, app.Options{})

	c1 := h.dial(nil)
	sid := h.newSession(c1, "disc")
	resCh := c1.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")})
	waitActivity(t, h, sid, "working", 5*time.Second)

	// Drop the only client mid-turn.
	c1.conn.Close()
	select {
	case <-resCh:
	case <-time.After(5 * time.Second):
		t.Fatal("prompt call did not return after the client disconnected")
	}

	// The turn must still complete on the server.
	waitActivity(t, h, sid, "idle", 10*time.Second)

	c2 := h.dial(nil)
	c2.mustCall("session/resume", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	raw := c2.mustCall("_com.wonderful/session/since_seq", map[string]any{"sessionId": sid, "sinceSeq": 0})
	var out struct {
		Updates        []map[string]any `json:"updates"`
		RequiresReload bool             `json:"requiresReload"`
		LastSeq        uint64           `json:"lastSeq"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode since_seq: %v (%s)", err, raw)
	}
	if out.RequiresReload {
		t.Fatalf("since_seq from 0 must not require a reload")
	}
	var text strings.Builder
	for _, u := range out.Updates {
		upd, _ := u["update"].(map[string]any)
		if upd == nil || upd["sessionUpdate"] != "agent_message_chunk" {
			continue
		}
		if c, ok := upd["content"].(map[string]any); ok {
			s, _ := c["text"].(string)
			text.WriteString(s)
		}
	}
	if !strings.Contains(text.String(), "slow answer") {
		t.Fatalf("recovered updates = %q (lastSeq=%d, updates=%d)", text.String(), out.LastSeq, len(out.Updates))
	}
}

// TestSessionDeleteRefusesActiveStates rejects session/delete while a turn is
// working or a question is awaiting input (0813 AC-4).
func TestSessionDeleteRefusesActiveStates(t *testing.T) {
	t.Run("working", func(t *testing.T) {
		slow := wftestkit.SSEOpenAITextChunks([]string{"a", "b"}, "stop", nil)
		delay := 250
		p := wftestkit.StartFakeProvider(t, wftestkit.Step{Fixture: &slow, ChunkDelayMS: &delay})
		h := newHarness(t, p, app.Options{})
		c := h.dial(nil)
		sid := h.newSession(c, "delwork")
		resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")})
		waitActivity(t, h, sid, "working", 5*time.Second)
		_, perr := c.call("session/delete", map[string]any{"sessionId": sid, "confirm": true})
		if perr == nil || perr.Data.Code != "WF7105" {
			t.Fatalf("delete while working = %+v, want WF7105", perr)
		}
		<-resCh
		waitActivity(t, h, sid, "idle", 5*time.Second)
	})

	t.Run("needs_input", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "ask_user",
				`{"questions":[{"id":"q1","question":"Pick one","options":[{"label":"A"},{"label":"B"}]}]}`)),
			wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
		)
		h := newHarness(t, p, app.Options{})
		c := h.dial(nil)
		sid := h.newSession(c, "delask")
		resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")})
		req := c.waitFor(10*time.Second, interactionRequested)
		if req == nil {
			t.Fatal("ask_user never opened an interaction")
		}
		waitActivity(t, h, sid, "needs_input", 5*time.Second)
		_, perr := c.call("session/delete", map[string]any{"sessionId": sid, "confirm": true})
		if perr == nil || perr.Data.Code != "WF7105" {
			t.Fatalf("delete while needs_input = %+v, want WF7105", perr)
		}
		params, _ := req["params"].(map[string]any)
		inter, _ := params["interaction"].(map[string]any)
		id, _ := inter["interactionId"].(string)
		c.mustCall("_com.wonderful/interaction/resolve", map[string]any{
			"sessionId": sid, "interactionId": id,
			"answers": []map[string]any{{"id": "q1", "selected": []string{"A"}}},
		})
		select {
		case <-resCh:
		case <-time.After(15 * time.Second):
			t.Fatal("prompt did not finish after resolving")
		}
	})

	// confirm=false is always rejected regardless of activity.
	t.Run("confirm_required", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t)
		h := newHarness(t, p, app.Options{})
		c := h.dial(nil)
		sid := h.newSession(c, "delconfirm")
		_, perr := c.call("session/delete", map[string]any{"sessionId": sid})
		if perr == nil || perr.Data.Code != "WF8102" {
			t.Fatalf("delete without confirm = %+v, want WF8102", perr)
		}
	})
}
