package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// replayUpdate builds one Seq==0 replay notification shaped like server/app's
// withReplayMeta (the shape that previously duplicated live entries).
func replayUpdate(sid, sessionUpdate, text string) map[string]any {
	return map[string]any{
		"sessionId": sid,
		"update": map[string]any{
			"sessionUpdate": sessionUpdate,
			"content":       map[string]any{"type": "text", "text": text},
		},
		"_meta": map[string]any{"com.wonderful/isReplay": true},
	}
}

func seedLiveTurn(h *harness, sid, prompt, reply string) {
	h.t.Helper()
	h.notify("session/update", map[string]any{
		"sessionId": sid,
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content":       map[string]any{"type": "text", "text": prompt},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.notify("session/update", map[string]any{
		"sessionId": sid,
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": reply},
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})
}

func sendReplayTurn(h *harness, sid, prompt, reply string) {
	h.t.Helper()
	h.notify("session/update", replayUpdate(sid, "user_message_chunk", prompt))
	h.notify("session/update", replayUpdate(sid, "agent_message_chunk", reply))
}

func assertSingleTurn(t *testing.T, h *harness, sid, prompt, reply string) {
	t.Helper()
	sm := h.m.State().Sessions[sid]
	if sm == nil {
		t.Fatalf("missing session model for %q", sid)
	}
	counts := map[reducer.EntryKind]int{}
	for _, e := range sm.Entries {
		counts[e.Kind]++
	}
	if counts[reducer.EntryUser] != 1 || counts[reducer.EntryAssistantText] != 1 {
		var got []string
		for _, e := range sm.Entries {
			got = append(got, string(e.Kind)+":"+e.Text)
		}
		t.Fatalf("replay duplicated transcript entries: %v", got)
	}
	screen := h.screen()
	for _, want := range []string{prompt, reply} {
		if n := strings.Count(screen, want); n != 1 {
			t.Fatalf("%q rendered %d times, want 1:\n%s", want, n, screen)
		}
	}
}

// TestAppResumeLoadDoesNotDuplicateTranscript verifies issue 0858 AC-0858-1:
// any session/load replay replaces the cached transcript instead of appending
// a second copy of live turns.
func TestAppResumeLoadDoesNotDuplicateTranscript(t *testing.T) {
	t.Run("ctrl+r picker", func(t *testing.T) {
		h := newHarness(t, nil)
		h.ready()
		seedSession(h, "s1", "resume-session", "/tmp", "idle")
		h.m.SelectSession("s1")
		seedLiveTurn(h, "s1", "only once", "TURN_1_OK")
		assertSingleTurn(t, h, "s1", "only once", "TURN_1_OK")

		h.rpc.setHandler("session/list", func(map[string]any) any {
			return map[string]any{"sessions": []map[string]any{
				{"sessionId": "s1", "title": "resume-session", "cwd": "/tmp"},
			}}
		})
		h.m.RunCmd(h.m.ApplyKey(ctrlRune('r')))
		h.key("enter")
		loads := h.rpc.callsOf("session/load")
		if len(loads) != 1 || loads[0].Params["sessionId"] != "s1" {
			t.Fatalf("Ctrl+R Enter did not call session/load for s1: %+v", loads)
		}
		sendReplayTurn(h, "s1", "only once", "TURN_1_OK")
		assertSingleTurn(t, h, "s1", "only once", "TURN_1_OK")
	})

	t.Run("syncSession via dashboard", func(t *testing.T) {
		h := newHarness(t, nil)
		h.ready()
		seedSession(h, "s1", "dashboard-session", "/tmp", "idle")
		h.m.SelectSession("s1")
		seedLiveTurn(h, "s1", "only once", "TURN_1_OK")

		h.m.RunCmd(h.m.ApplyKey(ctrlRune('\\')))
		if h.m.State().View != reducer.ViewDashboard {
			t.Fatalf("view = %v, want dashboard", h.m.State().View)
		}
		h.key("enter")
		loads := h.rpc.callsOf("session/load")
		if len(loads) != 1 || loads[0].Params["sessionId"] != "s1" {
			t.Fatalf("dashboard Enter did not call session/load for s1: %+v", loads)
		}
		sendReplayTurn(h, "s1", "only once", "TURN_1_OK")
		assertSingleTurn(t, h, "s1", "only once", "TURN_1_OK")
	})

	t.Run("reconnect reload", func(t *testing.T) {
		h := newHarness(t, nil)
		h.ready()
		seedSession(h, "s1", "reconnect-session", "/tmp", "idle")
		h.m.SelectSession("s1")
		seedLiveTurn(h, "s1", "only once", "TURN_1_OK")

		params, _ := json.Marshal(map[string]any{"sessionId": "s1"})
		h.m.RunCmd(h.m.ApplyInbound(client.Inbound{
			Kind: client.InboundSessionReload, Method: "session/load", Params: params,
		}))
		sendReplayTurn(h, "s1", "only once", "TURN_1_OK")
		assertSingleTurn(t, h, "s1", "only once", "TURN_1_OK")
	})
}
