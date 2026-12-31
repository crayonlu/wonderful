package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

func TestServerForkCreatesIndependentSession(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("history from source", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("only on fork", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "fork-src")
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("remember this")})

	raw := c.mustCall("_com.wonderful/session/fork", map[string]any{"sessionId": sid})
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.SessionID == "" {
		t.Fatalf("fork response %s", raw)
	}
	if out.SessionID == sid {
		t.Fatalf("fork returned the source id %s", sid)
	}

	listed := decode[struct {
		Sessions []struct {
			SessionID string `json:"sessionId"`
		} `json:"sessions"`
	}](t, c.mustCall("session/list", map[string]any{}))
	seenSrc, seenDst := false, false
	for _, s := range listed.Sessions {
		if s.SessionID == sid {
			seenSrc = true
		}
		if s.SessionID == out.SessionID {
			seenDst = true
		}
	}
	if !seenSrc || !seenDst {
		t.Fatalf("session/list missing source or fork: %+v", listed.Sessions)
	}

	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": out.SessionID, "cwd": mustAbs(t)})
	found := false
	for _, n := range c2.all() {
		if replayChunk(n) && strings.Contains(textOf(n), "history from source") {
			found = true
		}
	}
	if !found {
		t.Fatalf("loaded fork missing source history; frames = %v", c2.all())
	}

	c2.mustCall("session/prompt", map[string]any{"sessionId": out.SessionID, "prompt": promptText("fork turn")})

	c3 := h.dial(nil)
	c3.mustCall("session/load", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	for _, n := range c3.all() {
		if replayChunk(n) && strings.Contains(textOf(n), "only on fork") {
			t.Fatalf("source session replay included dest-only history")
		}
	}
	srcHasHistory := false
	for _, n := range c3.all() {
		if replayChunk(n) && strings.Contains(textOf(n), "history from source") {
			srcHasHistory = true
		}
	}
	if !srcHasHistory {
		t.Fatalf("source session lost history after fork; frames = %v", c3.all())
	}
}
