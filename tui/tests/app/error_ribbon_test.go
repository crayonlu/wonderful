package app_test

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/client"
)

// TestAppErrorBannerClearsAfterSuccessfulTurn verifies the 0860 error ribbon
// lifecycle: a recorded failure is dismissed when the same session returns to
// idle after a successful turn, new failures re-show it, and /clear still works.
func TestAppErrorBannerClearsAfterSuccessfulTurn(t *testing.T) {
	var promptHits atomic.Int64
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/prompt", func(map[string]any) any {
			if promptHits.Add(1) == 1 || promptHits.Load() == 3 {
				return rpcFailure{
					Code: -32000, Message: "WF2002 provider_retry_exhausted",
					Data: client.ErrorData{Code: "WF9001"},
				}
			}
			return map[string]any{"stopReason": "end_turn"}
		})
	})
	h.ready()
	seedSession(h, "s1", "ribbon-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	setActivity := func(activity string) {
		h.t.Helper()
		row := map[string]any{
			"sessionId": "s1", "title": "ribbon-session", "cwd": "/tmp",
			"activity": activity, "modelId": "fake/model",
			"lastChangeUnixMs": h.clock.UnixMilli(),
		}
		h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	}
	const banner = "WF9001: WF2002 provider_retry_exhausted"
	assertBanner := func(want bool, phase string) {
		h.t.Helper()
		got := strings.Contains(h.screen(), "! error: "+banner)
		if got != want {
			t.Fatalf("%s: banner present=%v want=%v:\n%s", phase, got, want, h.screen())
		}
	}

	// An inbound failure records an error even without a new prompt submission.
	h.m.RunCmd(h.m.ApplyInbound(client.Inbound{
		Kind: client.InboundResponseErr,
		Err: &client.Error{
			Code: -32000, Message: "WF2002 provider_retry_exhausted",
			Data: client.ErrorData{Code: "WF9001"},
		},
	}))
	assertBanner(true, "after inbound failure")

	// Working still shows the error; returning to idle clears it.
	setActivity("working")
	assertBanner(true, "while working")
	setActivity("idle")
	assertBanner(false, "after successful idle recovery")

	// A failed prompt pushes a fresh error banner.
	h.runes("first turn")
	h.key("enter")
	setActivity("failed")
	assertBanner(true, "after failed prompt")

	// A later successful prompt returning the session to idle clears it.
	h.runes("second turn")
	h.key("enter")
	setActivity("working")
	setActivity("idle")
	assertBanner(false, "after successful recovery turn")

	// A new failure re-shows the banner, and /clear still removes it.
	h.runes("third turn")
	h.key("enter")
	setActivity("failed")
	assertBanner(true, "after new failure")
	h.runes("/clear")
	h.key("enter")
	assertBanner(false, "after /clear")
}

func TestErrorBannerSurvivesLateWorkingSnapshot(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/prompt", func(map[string]any) any {
			return rpcFailure{
				Code: -32000, Message: "WF2002 provider_retry_exhausted",
				Data: client.ErrorData{Code: "WF9001"},
			}
		})
	})
	h.ready()
	seedSession(h, "s1", "race-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("first turn")
	h.key("enter")

	const banner = "WF9001: WF2002 provider_retry_exhausted"
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(h.screen(), "! error: "+banner) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(h.screen(), "! error: "+banner) {
		t.Fatalf("failure banner missing before late working:\n%s", h.screen())
	}
	set := func(activity string) {
		row := map[string]any{
			"sessionId": "s1", "title": "race-session", "cwd": "/tmp",
			"activity": activity, "modelId": "fake/model",
			"lastChangeUnixMs": h.clock.UnixMilli(),
		}
		h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	}
	set("working")
	set("idle")
	if !strings.Contains(h.screen(), "! error: "+banner) {
		t.Fatalf("late working snapshot cleared the failure banner:\n%s", h.screen())
	}
}
