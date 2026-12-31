package server_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

func TestSessionCancelReturnsCancelledStopReason(t *testing.T) {
	slow := wftestkit.SSEOpenAITextChunks([]string{"slow ", "answer"}, "stop", nil)
	delay := 400
	p := wftestkit.StartFakeProvider(t, wftestkit.Step{Fixture: &slow, ChunkDelayMS: &delay})
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "cancel-turn")

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")})
	waitActivity(t, h, sid, "working", 5*time.Second)
	if _, perr := c.call("session/cancel", map[string]any{"sessionId": sid}); perr != nil {
		t.Fatalf("session/cancel: %+v", perr)
	}

	select {
	case res := <-resCh:
		if res.err != nil {
			t.Fatalf("prompt transport error after cancel: %v", res.err)
		}
		if res.perr != nil {
			t.Fatalf("cancelled prompt returned RPC error %+v, want stopReason=cancelled", res.perr)
		}
		var out struct {
			StopReason string `json:"stopReason"`
		}
		if err := json.Unmarshal(res.res, &out); err != nil {
			t.Fatalf("decode prompt result: %v (%s)", err, res.res)
		}
		if out.StopReason != "cancelled" {
			t.Fatalf("stopReason = %q, want cancelled (%s)", out.StopReason, res.res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("session/prompt never returned after session/cancel")
	}
	waitActivity(t, h, sid, "idle", 5*time.Second)
}

func TestSessionCancelRequiresSessionID(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	_, perr := c.call("session/cancel", map[string]any{})
	if perr == nil || perr.Data.Code != "WF8102" {
		t.Fatalf("session/cancel without sessionId = %+v, want WF8102", perr)
	}
}
