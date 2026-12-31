package server_test

import (
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

func TestServerProjectsThinkingDeltaFromAgentEvent(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "thinking")
	h.srv.Hub().PublishAgent(sid, wfcore.ThinkingDelta{Gen: 1, Text: "live reason"})

	if n := c.waitFor(5*time.Second, func(n map[string]any) bool {
		return updateKind(n) == "agent_thought_chunk"
	}); n == nil {
		t.Fatal("agent_thought_chunk never arrived")
	}
	var thought map[string]any
	for _, n := range c.all() {
		_, u := sessionUpdateOf(n)
		if u != nil && u["sessionUpdate"] == "agent_thought_chunk" {
			thought = u
		}
	}
	if thought == nil || contentTextOf(thought) != "live reason" {
		t.Fatalf("agent_thought_chunk = %+v, want live reason", thought)
	}
}
