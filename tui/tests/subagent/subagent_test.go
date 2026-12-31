package subagent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/subagents"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func upd(sid string, seq uint64, body string) reducer.ServerUpdateMsg {
	return reducer.ServerUpdateMsg{SessionID: sid, Update: json.RawMessage(body), Seq: seq, Generation: 1}
}

func apply(t *testing.T, st *reducer.UiState, msgs ...reducer.Msg) *reducer.UiState {
	t.Helper()
	for _, m := range msgs {
		st, _ = reducer.Reduce(st, m)
	}
	return st
}

func session(t *testing.T, st *reducer.UiState, sid string) *reducer.SessionModel {
	t.Helper()
	sm := st.Sessions[sid]
	if sm == nil {
		t.Fatalf("session %s missing", sid)
	}
	return sm
}

func TestSubagentStatePatchNullVsOmittedAndReplace(t *testing.T) {
	st := reducer.NewState()
	st = apply(t, st, upd("p1", 1, `{"sessionUpdate":"subagent_update","sessionId":"c1","title":"reviewer","description":"check auth","state":{"state":"running"},"capabilities":{"cancel":true}}`))
	p := session(t, st, "p1")
	v := p.Subagents["c1"]
	if v.State != "running" || v.Title != "reviewer" || !v.HasCancelCap {
		t.Fatalf("initial view = %+v", v)
	}
	if !session(t, st, "c1").IsChild {
		t.Fatal("child session not marked IsChild")
	}

	// Omitted state keeps the previous value.
	st = apply(t, st, upd("p1", 2, `{"sessionUpdate":"subagent_update","sessionId":"c1","title":"reviewer-2"}`))
	v = session(t, st, "p1").Subagents["c1"]
	if v.State != "running" || v.Title != "reviewer-2" {
		t.Fatalf("omitted-state patch = %+v", v)
	}

	// JSON null means unconfirmed, never idle.
	st = apply(t, st, upd("p1", 3, `{"sessionUpdate":"subagent_update","sessionId":"c1","state":null}`))
	v = session(t, st, "p1").Subagents["c1"]
	if v.State != "unknown" {
		t.Fatalf("null state = %q, want unknown", v.State)
	}

	// A full object replaces state and stopReason.
	st = apply(t, st, upd("p1", 4, `{"sessionUpdate":"subagent_update","sessionId":"c1","state":{"state":"idle","stopReason":"error"}}`))
	v = session(t, st, "p1").Subagents["c1"]
	if v.State != "idle" || v.StopReason != "error" {
		t.Fatalf("idle+error = %+v", v)
	}
	st = apply(t, st, upd("p1", 5, `{"sessionUpdate":"subagent_update","sessionId":"c1","state":{"state":"idle"}}`))
	v = session(t, st, "p1").Subagents["c1"]
	if v.State != "idle" || v.StopReason != "" {
		t.Fatalf("idle without stopReason did not clear it: %+v", v)
	}

	// IDs are unique and announced in order.
	st = apply(t, st, upd("p1", 6, `{"sessionUpdate":"subagent_update","sessionId":"c2","title":"second"}`))
	st = apply(t, st, upd("p1", 7, `{"sessionUpdate":"subagent_update","sessionId":"c1","title":"again"}`))
	ids := session(t, st, "p1").SubagentIDs
	if strings.Join(ids, ",") != "c1,c2" {
		t.Fatalf("subagent order = %v, want c1,c2", ids)
	}
}

func TestChildEventsNeverMixIntoParentTranscript(t *testing.T) {
	st := reducer.NewState()
	st = apply(t, st,
		upd("p1", 1, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"parent-text"}}`),
		upd("p1", 2, `{"sessionUpdate":"subagent_update","sessionId":"c1","title":"worker","state":{"state":"running"}}`),
		upd("c1", 1, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"child-secret-text"}}`),
	)
	parentText := entryText(session(t, st, "p1"))
	childText := entryText(session(t, st, "c1"))
	if strings.Contains(parentText, "child-secret-text") {
		t.Fatalf("child text leaked into the parent transcript: %q", parentText)
	}
	if !strings.Contains(parentText, "parent-text") {
		t.Fatalf("parent text missing: %q", parentText)
	}
	if !strings.Contains(childText, "child-secret-text") {
		t.Fatalf("child text missing from child transcript: %q", childText)
	}
	if strings.Contains(childText, "parent-text") {
		t.Fatalf("parent text leaked into the child transcript: %q", childText)
	}
}

func entryText(sm *reducer.SessionModel) string {
	var b strings.Builder
	for _, e := range sm.Entries {
		b.WriteString(e.Text)
	}
	return b.String()
}

func TestChildSessionReadOnlyNeverSendsPrompt(t *testing.T) {
	st := reducer.NewState()
	st = apply(t, st, upd("p1", 1, `{"sessionUpdate":"subagent_update","sessionId":"c1","title":"worker","state":{"state":"running"},"capabilities":{"cancel":true}}`))
	child := session(t, st, "c1")
	parent := session(t, st, "p1")

	if got := subagents.Submit(child, "help me"); len(got) != 0 {
		t.Fatalf("child session produced prompt actions: %+v", got)
	}
	if reducer.CanPromptSession(child) {
		t.Fatal("CanPromptSession(child) = true")
	}
	acts := subagents.Submit(parent, "help me")
	if len(acts) != 1 || acts[0].Kind != subagents.ActionPrompt || acts[0].SessionID != "p1" {
		t.Fatalf("parent actions = %+v", acts)
	}
	if !reducer.CanPromptSession(parent) {
		t.Fatal("CanPromptSession(parent) = false")
	}
}

func TestChildCancelOnlyWithCapability(t *testing.T) {
	st := reducer.NewState()
	// c1 declares cancel, c2 does not.
	st = apply(t, st,
		upd("p1", 1, `{"sessionUpdate":"subagent_update","sessionId":"c1","state":{"state":"running"},"capabilities":{"cancel":true}}`),
		upd("p1", 2, `{"sessionUpdate":"subagent_update","sessionId":"c2","state":{"state":"running"}}`),
	)
	parent := session(t, st, "p1")
	act, ok := subagents.Cancel(parent, "c1")
	if !ok || act.Kind != subagents.ActionCancel || act.SessionID != "c1" {
		t.Fatalf("cancel c1 = (%+v,%v)", act, ok)
	}
	if _, ok := subagents.Cancel(parent, "c2"); ok {
		t.Fatal("cancel allowed without capabilities.cancel")
	}
	if _, ok := subagents.Cancel(parent, "missing"); ok {
		t.Fatal("cancel allowed for an unknown child")
	}

	// Nested back navigation: root -> sub1 -> sub2.
	st = apply(t, st,
		upd("root", 3, `{"sessionUpdate":"subagent_update","sessionId":"sub1","state":{"state":"running"}}`),
		upd("sub1", 1, `{"sessionUpdate":"subagent_update","sessionId":"sub2","state":{"state":"running"}}`),
	)
	if got := subagents.Back(session(t, st, "sub2")); got != "sub1" {
		t.Fatalf("sub2 back = %q, want sub1", got)
	}
	if got := subagents.Back(session(t, st, "sub1")); got != "root" {
		t.Fatalf("sub1 back = %q, want root", got)
	}
	if got := subagents.Back(session(t, st, "root")); got != "" {
		t.Fatalf("root back = %q, want empty", got)
	}
}

func TestParentWithSubagentCardsAndChildDetailGolden(t *testing.T) {
	dir := filepath.Join("..", "testdata", "subagent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	parent := &reducer.SessionModel{
		SessionID:   "p1",
		SubagentIDs: []string{"c1", "c2", "c3"},
		Subagents: map[string]reducer.SubagentView{
			"c1": {ID: "c1", ParentID: "p1", Title: "reviewer", Description: "审查鉴权逻辑", State: "running", HasCancelCap: true},
			"c2": {ID: "c2", ParentID: "p1", Title: "tester", Description: "run tests", State: "requires_action"},
			"c3": {ID: "c3", ParentID: "p1", Title: "explorer", State: "idle", StopReason: "end_turn"},
		},
	}
	var b strings.Builder
	b.WriteString("parent session p1\n")
	for _, id := range parent.SubagentIDs {
		line := "  " + subagents.RenderCard(parent.Subagents[id])
		if textutil.Width(line) > 80 {
			t.Fatalf("card line too wide: %q", line)
		}
		b.WriteString(line + "\n")
	}
	child := &reducer.SessionModel{SessionID: "c1", IsChild: true, ParentSessionID: "p1"}
	v := parent.Subagents["c1"]
	b.WriteString(subagents.RenderChildBanner(child, &v) + "\n")
	got := b.String()

	if !strings.Contains(got, "● needs input") || !strings.Contains(got, "◌ reviewer") || !strings.Contains(got, "○ explorer") {
		t.Fatalf("cards missing state glyphs:\n%s", got)
	}
	if !strings.Contains(got, "read-only observer") {
		t.Fatalf("child banner missing read-only notice:\n%s", got)
	}
	if strings.Contains(got, "[needs input]") {
		t.Fatalf("card duplicated [needs input] badge:\n%s", got)
	}
	p := filepath.Join(dir, "parent_cards_and_child_80.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", p, err)
	}
	if string(want) != got {
		t.Fatalf("golden mismatch:\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}
}
