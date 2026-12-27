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
)

func planReviewRequested(n map[string]any) bool {
	return n["method"] == "_com.wonderful/session/plan_review"
}

func planModeStart(t *testing.T, c *client, sid, goal string) {
	t.Helper()
	if _, perr := opCall(c, sid, "plan.enter", map[string]any{"goal": goal}); perr != nil {
		t.Fatalf("plan.enter: %+v", perr)
	}
}

func planModeState(t *testing.T, c *client, sid string) string {
	t.Helper()
	raw, perr := opCall(c, sid, "plan.view", nil)
	if perr != nil {
		t.Fatalf("plan.view: %+v", perr)
	}
	var out struct {
		Result struct {
			State string `json:"state"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode plan.view: %v (%s)", err, raw)
	}
	return out.Result.State
}

func waitPromptResult(t *testing.T, ch <-chan asyncCall, timeout time.Duration) asyncCall {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(timeout):
		t.Fatal("session/prompt did not finish")
		return asyncCall{}
	}
}

func resolvePlanReview(t *testing.T, c *client, sid, iid string, params map[string]any) {
	t.Helper()
	if _, perr := c.call("_com.wonderful/interaction/resolve", params); perr != nil {
		t.Fatalf("resolve plan review: %+v", perr)
	}
}

// TestPlanApproveUnlocksExecution: approving the plan through the C/S plan
// review flow flips the real wfplan.Gate to approved and lets the following
// write tool run (0826 AC-2).
func TestPlanApproveUnlocksExecution(t *testing.T) {
	ws, err := os.MkdirTemp("/tmp", "wfplana")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	outPath := filepath.Join(ws, "out.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "exit_plan_mode", `{}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "write", fmt.Sprintf(`{"path":%q,"content":"implemented"}`, outPath))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "planapprove", ws)
	planModeStart(t, c, sid, "implement feature")

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("start")})
	req := c.waitFor(10*time.Second, planReviewRequested)
	if req == nil {
		t.Fatal("server never sent _com.wonderful/session/plan_review")
	}
	params, _ := req["params"].(map[string]any)
	iid, _ := params["interactionId"].(string)
	if iid == "" {
		t.Fatalf("plan review has no interactionId: %v", req)
	}
	if txt, _ := params["planText"].(string); !strings.Contains(txt, "#") {
		t.Fatalf("planText = %q, want the seeded plan.md body", txt)
	}
	resolvePlanReview(t, c, sid, iid, map[string]any{
		"sessionId": sid, "interactionId": iid, "outcome": "approve",
	})
	res := waitPromptResult(t, resCh, 20*time.Second)
	if res.err != nil || res.perr != nil {
		t.Fatalf("prompt after approval: err=%v perr=%+v", res.err, res.perr)
	}
	got, err := os.ReadFile(outPath)
	if err != nil || string(got) != "implemented" {
		t.Fatalf("write did not run after approval: content=%q err=%v", got, err)
	}
	if st := planModeState(t, c, sid); st != "approved" {
		t.Fatalf("plan state = %q, want approved", st)
	}
}

// TestPlanRequestChangesKeepsPlanModeAndSendsFeedback: "request changes" must
// not approve; it returns the comment to the model, keeps plan mode on and
// keeps blocking writes (0826 AC-3).
func TestPlanRequestChangesKeepsPlanModeAndSendsFeedback(t *testing.T) {
	ws, err := os.MkdirTemp("/tmp", "wfplanrc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	outPath := filepath.Join(ws, "out.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "exit_plan_mode", `{}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "write", fmt.Sprintf(`{"path":%q,"content":"should-not-write"}`, outPath))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("revised", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "planrc", ws)
	planModeStart(t, c, sid, "implement feature")

	const feedback = "把数据库换成 SQLite"
	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("start")})
	req := c.waitFor(10*time.Second, planReviewRequested)
	if req == nil {
		t.Fatal("server never sent _com.wonderful/session/plan_review")
	}
	params, _ := req["params"].(map[string]any)
	iid, _ := params["interactionId"].(string)
	resolvePlanReview(t, c, sid, iid, map[string]any{
		"sessionId": sid, "interactionId": iid, "outcome": "request_changes", "comment": feedback,
	})
	res := waitPromptResult(t, resCh, 20*time.Second)
	if res.err != nil || res.perr != nil {
		t.Fatalf("prompt after request_changes: err=%v perr=%+v", res.err, res.perr)
	}
	if _, err := os.Stat(outPath); err == nil {
		t.Fatal("write ran while the plan was not approved")
	}
	if st := planModeState(t, c, sid); st != "planning" {
		t.Fatalf("plan state = %q, want planning (not approved)", st)
	}
	found := false
	for i, r := range p.Requests() {
		if i == 0 {
			continue
		}
		if strings.Contains(string(r.Body), feedback) {
			found = true
		}
	}
	if !found {
		t.Fatalf("review feedback never reached the model (requests=%d)", len(p.Requests()))
	}
}

// TestPlanQuitExitsWithoutApproval: quitting plan mode leaves the gate Off and
// never marks it approved (0826 AC-4).
func TestPlanQuitExitsWithoutApproval(t *testing.T) {
	ws, err := os.MkdirTemp("/tmp", "wfplanq")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "exit_plan_mode", `{}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("stopped", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "planquit", ws)
	planModeStart(t, c, sid, "implement feature")

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("start")})
	req := c.waitFor(10*time.Second, planReviewRequested)
	if req == nil {
		t.Fatal("server never sent _com.wonderful/session/plan_review")
	}
	params, _ := req["params"].(map[string]any)
	iid, _ := params["interactionId"].(string)
	resolvePlanReview(t, c, sid, iid, map[string]any{
		"sessionId": sid, "interactionId": iid, "outcome": "quit",
	})
	_ = waitPromptResult(t, resCh, 20*time.Second)
	if st := planModeState(t, c, sid); st != "off" {
		t.Fatalf("plan state after quit = %q, want off", st)
	}
}
