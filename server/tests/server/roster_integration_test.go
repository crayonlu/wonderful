package server_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/proto"
)

type asyncCall struct {
	res  json.RawMessage
	perr *proto.Error
	err  error
}

// callAsync sends one JSON-RPC call on a goroutine so the test can act while
// the server is still running the turn.
func (c *client) callAsync(method string, params any) <-chan asyncCall {
	ch := make(chan asyncCall, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, perr, err := c.conn.Call(ctx, method, params)
		ch <- asyncCall{res: res, perr: perr, err: err}
	}()
	return ch
}

// rosterActivityOf extracts the activity the roster/changed notification
// reports for sid ("" when the notification does not mention the session).
func rosterActivityOf(n map[string]any, sid string) string {
	if n["method"] != "_com.wonderful/roster/changed" {
		return ""
	}
	p, _ := n["params"].(map[string]any)
	ups, _ := p["upserted"].([]any)
	for _, u := range ups {
		m, _ := u.(map[string]any)
		if m["sessionId"] == sid {
			s, _ := m["activity"].(string)
			return s
		}
	}
	return ""
}

func waitActivity(t *testing.T, h *harness, sid, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var got string
	for time.Now().Before(deadline) {
		if e, ok := findRosterEntry(t, h.srv, sid); ok {
			got = string(e.Activity)
			if got == want {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("roster activity for %s = %q, want %q", sid, got, want)
}

// TestRosterFollowsRealTurnAndAskLifecycle drives a real turn that calls
// ask_user and asserts the roster walks idle -> working -> needs_input -> idle
// while roster/changed notifications carry each transition (0812 AC-3).
func TestRosterFollowsRealTurnAndAskLifecycle(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "ask_user",
			`{"questions":[{"id":"q1","question":"Pick one","options":[{"label":"A"},{"label":"B"}]}]}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	c.mustCall("_com.wonderful/roster/subscribe", map[string]any{})
	sid := h.newSession(c, "rosterlife")
	waitActivity(t, h, sid, "idle", 5*time.Second)

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")})

	req := c.waitFor(10*time.Second, interactionRequested)
	if req == nil {
		t.Fatal("ask_user never opened an interaction")
	}
	waitActivity(t, h, sid, "needs_input", 5*time.Second)

	params, _ := req["params"].(map[string]any)
	inter, _ := params["interaction"].(map[string]any)
	id, _ := inter["interactionId"].(string)
	if id == "" {
		t.Fatalf("interaction notification has no interactionId: %v", req)
	}
	if _, perr := c.call("_com.wonderful/interaction/resolve", map[string]any{
		"sessionId": sid, "interactionId": id,
		"answers": []map[string]any{{"id": "q1", "selected": []string{"A"}}},
	}); perr != nil {
		t.Fatalf("resolve interaction: %+v", perr)
	}
	select {
	case res := <-resCh:
		if res.err != nil || res.perr != nil {
			t.Fatalf("prompt failed: err=%v perr=%+v", res.err, res.perr)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("session/prompt never returned after answering")
	}
	waitActivity(t, h, sid, "idle", 5*time.Second)

	// The notification stream must have carried every transition, in order:
	// working first, then needs_input, then idle (the initial idle from
	// session/new precedes them).
	notes := c.all()
	findAfter := func(from int, want string) int {
		for i := from; i < len(notes); i++ {
			if rosterActivityOf(notes[i], sid) == want {
				return i
			}
		}
		return -1
	}
	wi := findAfter(0, "working")
	if wi < 0 {
		t.Fatalf("roster/changed never reported working; frames=%d", len(notes))
	}
	ni := findAfter(wi+1, "needs_input")
	if ni < 0 {
		t.Fatalf("roster/changed never reported needs_input after working (working at %d)", wi)
	}
	if ii := findAfter(ni+1, "idle"); ii < 0 {
		t.Fatalf("roster/changed never reported idle after needs_input (needs_input at %d)", ni)
	}
	// Roster rows must stay top-level only (the ask flow spawned no subagent
	// here, but make sure no phantom rows appeared).
	if entries := h.srv.Roster(); len(entries) != 1 || entries[0].SessionID != sid {
		t.Fatalf("roster entries = %+v, want only %s", entries, sid)
	}
}
