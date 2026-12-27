package server_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/roster"
)

func waitRosterActivity(t *testing.T, h *harness, sid string, want roster.Activity) roster.RosterEntry {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if e, ok := findRosterEntry(t, h.srv, sid); ok && e.Activity == want {
			return e
		}
		time.Sleep(20 * time.Millisecond)
	}
	e, _ := findRosterEntry(t, h.srv, sid)
	t.Fatalf("session %s activity never became %q (last=%+v)", sid, want, e)
	return roster.RosterEntry{}
}

func TestServerAutoTitleAndFailedSessionRecovery(t *testing.T) {
	ws, err := os.MkdirTemp("/tmp", "wfrecover")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	p := wftestkit.StartFakeProvider(t,
		wftestkit.StatusStep(500, `{"error":"upstream failure"}`),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("RECOVERED_REPLY", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	// No _meta title: the first user prompt must auto-name this session.
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(c.mustCall("session/new", map[string]any{"cwd": ws}), &created); err != nil || created.SessionID == "" {
		t.Fatalf("session/new: %v (%+v)", err, created)
	}
	sid := created.SessionID

	_, perr := c.call("session/prompt", map[string]any{
		"sessionId": sid, "prompt": promptText("  fix   auth\n  middleware  "),
	})
	if perr == nil {
		t.Fatal("first turn was expected to fail with provider HTTP 500")
	}
	failed := waitRosterActivity(t, h, sid, roster.ActFailed)
	if failed.Title != "fix auth middleware" {
		t.Fatalf("auto-title = %q, want %q", failed.Title, "fix auth middleware")
	}
	snap, err := h.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	override := ""
	for _, m := range snap.Members {
		if m.SessionID == sid {
			override = m.TitleOverride
		}
	}
	if override != "fix auth middleware" {
		t.Fatalf("title override not persisted: %q", override)
	}

	// The next successful turn must clear the failed terminal state.
	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("try again")})
	gotReply := false
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && !gotReply {
		for _, n := range c.all() {
			if textOf(n) == "RECOVERED_REPLY" {
				gotReply = true
				break
			}
		}
		if !gotReply {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !gotReply {
		t.Fatal("second turn never streamed RECOVERED_REPLY")
	}
	res := waitPromptResult(t, resCh, 10*time.Second)
	if res.err != nil || res.perr != nil {
		t.Fatalf("second prompt failed: err=%v perr=%+v", res.err, res.perr)
	}
	idle := waitRosterActivity(t, h, sid, roster.ActIdle)
	if idle.Title != "fix auth middleware" {
		t.Fatalf("auto-title overwritten by later prompt: %q", idle.Title)
	}
}

func TestResolveClientInteractionAcceptsDecisionField(t *testing.T) {
	ws, err := os.MkdirTemp("/tmp", "wfdecide")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	outPath := filepath.Join(ws, "implemented.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "exit_plan_mode", `{}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "write", fmt.Sprintf(`{"path":%q,"content":"approved"}`, outPath))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "decide", ws)
	planModeStart(t, c, sid, "implement feature")

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("start")})
	req := c.waitFor(10*time.Second, planReviewRequested)
	if req == nil {
		t.Fatal("server never sent plan review")
	}
	params, _ := req["params"].(map[string]any)
	iid, _ := params["interactionId"].(string)
	resolvePlanReview(t, c, sid, iid, map[string]any{
		"sessionId": sid, "interactionId": iid, "decision": "approve",
	})
	res := waitPromptResult(t, resCh, 20*time.Second)
	if res.err != nil || res.perr != nil {
		t.Fatalf("plan approve via decision field failed: err=%v perr=%+v", res.err, res.perr)
	}
	body, err := os.ReadFile(outPath)
	if err != nil || !strings.Contains(string(body), "approved") {
		t.Fatalf("approved plan did not execute write: body=%q err=%v", body, err)
	}
}
