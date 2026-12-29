package server_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/server/app"
)

func userChunkText(n map[string]any) string {
	if n["method"] != "session/update" {
		return ""
	}
	p, _ := n["params"].(map[string]any)
	upd, _ := p["update"].(map[string]any)
	if upd == nil || upd["sessionUpdate"] != "user_message_chunk" {
		return ""
	}
	c, _ := upd["content"].(map[string]any)
	text, _ := c["text"].(string)
	return text
}

func countUserChunkText(notes []map[string]any, want string) int {
	n := 0
	for _, note := range notes {
		if userChunkText(note) == want {
			n++
		}
	}
	return n
}

// TestSyntheticUserMessagesAreNotProjected verifies that neither durable replay
// nor live hub projection emits harness-injected user turns as
// user_message_chunk notifications (0848).
func TestSyntheticUserMessagesAreNotProjected(t *testing.T) {
	h := newHarness(t, nil, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "synthetic")

	drv, ok := h.srv.Registry().Driver(sid)
	if !ok {
		t.Fatalf("no driver for %s", sid)
	}
	cx := &wfcontrol.ControlCtx{}
	drv.BindControlSeams(cx)
	if cx.Session == nil {
		t.Fatal("control seam did not expose durable session")
	}
	for _, m := range []message.ItemUser{
		{ID: wfdurable.RuntimeContextID, Content: []message.Content{{Type: "text", Text: "<runtime-context>\nworkspace: /tmp\n</runtime-context>"}}},
		{ID: "hook-stop-1", SyntheticReason: message.SyntheticSystemReminder, Content: []message.Content{{Type: "text", Text: "<system-reminder>stop hook</system-reminder>"}}},
		{ID: "guard", Content: []message.Content{{Type: "text", Text: "SYNTHETIC_GUARD_TEXT"}}},
		{Content: []message.Content{{Type: "text", Text: "REAL_USER_TASK"}}},
	} {
		if _, err := cx.Session.AppendUserMessage(t.Context(), wfdurable.RootConversationID, m); err != nil {
			t.Fatal(err)
		}
	}

	// Replay via session/load on a fresh connection.
	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	replayed := c2.all()
	if got := countUserChunkText(replayed, "REAL_USER_TASK"); got != 1 {
		t.Fatalf("replay projected real user task %d times, want 1", got)
	}
	for _, n := range replayed {
		text := userChunkText(n)
		if text == "" || text == "REAL_USER_TASK" {
			continue
		}
		t.Fatalf("replay projected synthetic user message: %q", text)
	}

	// Live projection: synthetic user chunks are dropped, real user text passes.
	for _, payload := range []map[string]any{
		{"type": "user_text_chunk", "text": "<runtime-context>\nLIVE_SYNTH\n</runtime-context>"},
		{"type": "user_text_chunk", "text": "<system-reminder>LIVE_REMINDER</system-reminder>", "synthetic_reason": message.SyntheticSystemReminder},
		{"type": "user_text_chunk", "text": "LIVE_GUARD", "synthetic_reason": message.SyntheticCompaction},
		{"type": "user_text_chunk", "text": "LIVE_REAL_TASK"},
	} {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		h.srv.Hub().Publish(sid, "user_text_chunk", 0, raw, false)
	}
	if n := c.waitFor(3*time.Second, func(n map[string]any) bool {
		return userChunkText(n) == "LIVE_REAL_TASK"
	}); n == nil {
		t.Fatalf("live projection did not emit real user text chunk (frames=%d)", len(c.all()))
	}
	live := c.all()
	if got := countUserChunkText(live, "LIVE_REAL_TASK"); got != 1 {
		t.Fatalf("live projected real user task %d times, want 1", got)
	}
	for _, n := range live {
		text := userChunkText(n)
		if text == "" || text == "LIVE_REAL_TASK" {
			continue
		}
		if strings.Contains(text, "LIVE_SYNTH") || strings.Contains(text, "LIVE_REMINDER") || text == "LIVE_GUARD" {
			t.Fatalf("live projected synthetic user message: %q", text)
		}
	}
}
