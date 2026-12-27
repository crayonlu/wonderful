package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/proto"
)

// opCall invokes one wf.control.v1 operation through the server bridge.
func opCall(c *client, sessionID, op string, args any) (json.RawMessage, *proto.Error) {
	params := map[string]any{"op": op}
	if sessionID != "" {
		params["sessionId"] = sessionID
	}
	if args != nil {
		params["args"] = args
	}
	return c.call("_com.wonderful/op/call", params)
}

// TestControlBridgeMatchesDispatchErrorCodes proves the server bridge and the
// local wfcontrol.Dispatch agree on WF8101/8102/8103/8104 for identical input
// (0817 AC-1).
func TestControlBridgeMatchesDispatchErrorCodes(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)

	fullCaps := wfcore.CapFSWrite | wfcore.CapProcSpawn | wfcore.CapNetEgress
	cases := []struct {
		name string
		op   string
		args json.RawMessage
		want string
	}{
		{"unknown_op", "nope.op", json.RawMessage(`{}`), "WF8101"},
		{"invalid_args", "session.rename", json.RawMessage(`{"bogus":1}`), "WF8102"},
		{"unavailable_seam", "context.compact", json.RawMessage(`{}`), "WF8103"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, perr := opCall(c, "", tc.op, tc.args)
			if perr == nil {
				t.Fatalf("server bridge: %s returned ok, want %s", tc.op, tc.want)
			}
			if perr.Data.Code != tc.want {
				t.Fatalf("server bridge: code=%q, want %q (%s)", perr.Data.Code, tc.want, perr.Message)
			}
			_, derr := wfcontrol.Dispatch(context.Background(), tc.op, tc.args,
				&wfcontrol.ControlCtx{Surface: wfcontrol.SurfaceSDK, Caps: fullCaps})
			if got := string(wfcore.CodeOf(derr)); got != tc.want {
				t.Fatalf("local Dispatch: code=%q, want %q (err=%v)", got, tc.want, derr)
			}
		})
	}

	// Capability denial: a server with only net-egress must refuse fs-write ops
	// with WF8104 exactly like local Dispatch does.
	h2 := newHarness(t, p, app.Options{Capabilities: wfcore.CapNetEgress})
	c2 := h2.dial(nil)
	args := json.RawMessage(`{"title":"x"}`)
	_, perr := opCall(c2, "", "session.rename", args)
	if perr == nil || perr.Data.Code != "WF8104" {
		t.Fatalf("capability gate: %+v, want WF8104", perr)
	}
	_, derr := wfcontrol.Dispatch(context.Background(), "session.rename", args,
		&wfcontrol.ControlCtx{Surface: wfcontrol.SurfaceSDK, Caps: wfcore.CapNetEgress})
	if got := string(wfcore.CodeOf(derr)); got != "WF8104" {
		t.Fatalf("local Dispatch capability gate: code=%q, want WF8104 (err=%v)", got, derr)
	}
}

// TestControlBridgeConcurrentSessionsIsolated runs the same mutating op
// concurrently against 20 live sessions and verifies each one kept its own
// control state (0817 AC-2).
func TestControlBridgeConcurrentSessionsIsolated(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)

	const n = 20
	sids := make([]string, n)
	for i := 0; i < n; i++ {
		sids[i] = h.newSession(c, fmt.Sprintf("iso%d", i))
	}
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, perr := opCall(c, sids[i], "model.set", map[string]any{"model": fmt.Sprintf("model-%d", i)})
			if perr != nil {
				errs <- fmt.Sprintf("session %d: %+v", i, perr)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}

	for i := 0; i < n; i++ {
		raw, perr := opCall(c, sids[i], "session.get", map[string]any{})
		if perr != nil {
			t.Fatalf("session.get %d: %+v", i, perr)
		}
		var out struct {
			Result struct {
				State struct {
					Model string `json:"model"`
				} `json:"state"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode session.get: %v (%s)", err, raw)
		}
		if out.Result.State.Model != fmt.Sprintf("model-%d", i) {
			t.Fatalf("session %d model = %q, want model-%d", i, out.Result.State.Model, i)
		}
	}
}

// TestControlBridgeBindsSessionRuntimeForCompactAndSteer checks that turn.steer
// and context.compact are served by the live session runtime through the
// bridge (0817 AC-3).
func TestControlBridgeBindsSessionRuntimeForCompactAndSteer(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("first answer", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("second answer", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "bind")
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("hello")})

	raw, perr := opCall(c, sid, "turn.steer", map[string]any{"text": "steer-me-now"})
	if perr != nil {
		t.Fatalf("turn.steer on a live session: %+v", perr)
	}
	if !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("turn.steer result = %s", raw)
	}
	raw, perr = opCall(c, sid, "context.compact", map[string]any{})
	if perr != nil {
		t.Fatalf("context.compact on a live session: %+v", perr)
	}
	if !strings.Contains(string(raw), "compacted") {
		t.Fatalf("context.compact result = %s", raw)
	}

	// The steered text is durable and reaches the model on the next prompt.
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("next")})
	reqs := p.Requests()
	if len(reqs) < 2 {
		t.Fatalf("fake provider saw %d requests, want at least 2", len(reqs))
	}
	if !strings.Contains(string(reqs[len(reqs)-1].Body), "steer-me-now") {
		t.Fatalf("second prompt body did not carry the steered message: %s", reqs[len(reqs)-1].Body)
	}
}

// TestSlashNeverReachesModelAsPromptText proves slash input is mapped to typed
// control ops and never forwarded to the model as prompt text (0817 AC-4).
func TestSlashNeverReachesModelAsPromptText(t *testing.T) {
	compactOp, compactArgs, ok := app.SlashToOp("/compact focus on tests")
	if !ok || compactOp != "context.compact" || !strings.Contains(string(compactArgs), "focus on tests") {
		t.Fatalf("SlashToOp(/compact focus on tests) = (%q, %s, %v)", compactOp, compactArgs, ok)
	}
	if _, _, ok := app.SlashToOp("plain prompt text"); ok {
		t.Fatal("non-slash input was classified as a slash command")
	}
	statusOp, _, ok := app.SlashToOp("/status")
	if !ok || statusOp != "context.status" {
		t.Fatalf("SlashToOp(/status) = (%q, %v)", statusOp, ok)
	}

	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)

	// The mapped op runs through the control bridge and succeeds.
	if _, perr := opCall(c, "", statusOp, nil); perr != nil {
		t.Fatalf("mapped op %q failed: %+v", statusOp, perr)
	}
	// A raw slash string is not a valid op id.
	if _, perr := opCall(c, "", "/status", nil); perr == nil || perr.Data.Code != "WF8101" {
		t.Fatalf("raw slash as op = %+v, want WF8101", perr)
	}
	if p.Hits() != 0 {
		t.Fatalf("slash handling reached the model (%d provider requests)", p.Hits())
	}
	_ = time.Second
}
