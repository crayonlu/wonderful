package server_test

import (
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

func TestRosterLastChangeUnixMSDoesNotResetOnUnrelatedRecompute(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok2", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	c.mustCall("_com.wonderful/roster/subscribe", map[string]any{})
	sid1 := h.newSession(c, "recency-one")
	sid2 := h.newSession(c, "recency-two")

	waitActivity(t, h, sid1, "idle", 5*time.Second)
	waitActivity(t, h, sid2, "idle", 5*time.Second)
	e1a, ok := findRosterEntry(t, h.srv, sid1)
	if !ok {
		t.Fatal("missing roster entry for sid1")
	}
	time.Sleep(25 * time.Millisecond)

	// Pinning is a workspace UI preference, not session activity: recompute must
	// keep LastChangeUnixMS stable for unrelated sessions.
	c.mustCall("_com.wonderful/workspace/pin", map[string]any{"sessionId": sid2, "pinned": true})
	e1b, _ := findRosterEntry(t, h.srv, sid1)
	if e1b.LastChangeUnixMS != e1a.LastChangeUnixMS {
		t.Fatalf("pin on sid2 reset LastChangeUnixMS of sid1: %d -> %d", e1a.LastChangeUnixMS, e1b.LastChangeUnixMS)
	}
}
