package app_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func activeRosterRow(h *realTUI) (string, reducer.RosterRow) {
	for sid, row := range h.m.State().Roster {
		return sid, row
	}
	return "", reducer.RosterRow{}
}

func modalPermNil(m *app.Model) bool {
	v := reflect.ValueOf(m).Elem().FieldByName("perm")
	return !v.IsValid() || v.IsNil()
}

func TestRealServerTUIZeroConfigDispatchAutoTitleAndPin(t *testing.T) {
	sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseOpenAIText("AUTH_MIDDLEWARE_FIXED"))
	}))
	defer sse.Close()
	proc := startRealServer(t, sse.URL)
	h := newRealTUI(t, proc)

	// Empty dashboard: typing a task + Enter creates a session and sends the
	// prompt through the real server with zero config.toml (0840/0839).
	h.runes("fix auth middleware")
	h.key("enter")
	h.waitFor(func() bool {
		return strings.Contains(h.screen(), "AUTH_MIDDLEWARE_FIXED")
	}, "real streaming reply on empty-dashboard dispatch")
	sid, row := activeRosterRow(h)
	if sid == "" || row.Title != "fix auth middleware" {
		t.Fatalf("auto-title missing on real server: sid=%q row=%+v\nscreen:\n%s", sid, row, h.screen())
	}

	h.key("esc") // unfocus prompt
	h.key("esc") // dashboard
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("Esc ladder did not return to dashboard:\n%s", h.screen())
	}
	if !strings.Contains(h.screen(), "fix auth middleware") {
		t.Fatalf("dashboard row missing auto-title:\n%s", h.screen())
	}
	h.key("ctrl+t")
	h.waitFor(func() bool {
		r, ok := h.rosterEntry(sid)
		return ok && r.Pinned
	}, "real _com.wonderful/workspace/pin persistence")
	if strings.Contains(h.screen(), "method not found") || strings.Contains(h.screen(), "▎ ! ") {
		t.Fatalf("Ctrl+T showed an error banner:\n%s", h.screen())
	}
}

func TestRealServerTUIPermissionShowsRealTargetAndExecutesTool(t *testing.T) {
	var targetRef atomic.Pointer[string]
	var hits atomic.Int64
	sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if hits.Add(1) == 1 {
			args := fmt.Sprintf(`{"path":%q,"content":"written-by-tool"}`, *targetRef.Load())
			fmt.Fprint(w, sseOpenAIToolCall("call_8f3a9", "write", args))
			return
		}
		fmt.Fprint(w, sseOpenAIText("DONE_WRITING"))
	}))
	defer sse.Close()
	proc := startRealServer(t, sse.URL)
	// Short absolute path inside the server's workspace so the modal renders it
	// losslessly on one line and the write stays inside the sandbox.
	target := filepath.Join(proc.ws, "notes.txt")
	targetRef.Store(&target)
	h := newRealTUI(t, proc)

	h.runes("write notes")
	h.key("enter")
	h.waitFor(func() bool {
		return strings.Contains(h.screen(), "permission required")
	}, "real session/request_permission modal")
	screen := h.screen()
	if !strings.Contains(screen, target) {
		t.Fatalf("permission modal did not show real target path %q:\n%s", target, screen)
	}
	if strings.Contains(screen, "call_8f3a9") {
		t.Fatalf("permission modal leaked opaque ToolCallID:\n%s", screen)
	}
	h.key("enter") // approve
	h.waitFor(func() bool {
		_, err := os.ReadFile(target)
		return err == nil && modalPermNil(h.m) && strings.Contains(h.screen(), "DONE_WRITING")
	}, "approved tool write + modal dismissal + turn completion")
	body, err := os.ReadFile(target)
	if err != nil || string(body) != "written-by-tool" {
		t.Fatalf("tool did not write target: body=%q err=%v", body, err)
	}
	if !modalPermNil(h.m) || len(h.m.State().Interactions) != 0 {
		t.Fatalf("permission modal left a ghost:\n%s", h.screen())
	}
}

func TestRealServerTUISlashFeedbackAndRecoveryFromFailure(t *testing.T) {
	var hits atomic.Int64
	sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"upstream failure"}`)
			return
		}
		fmt.Fprint(w, sseOpenAIText("SECOND_TURN_OK"))
	}))
	defer sse.Close()
	proc := startRealServer(t, sse.URL)
	h := newRealTUI(t, proc)

	h.runes("first turn")
	h.key("enter")
	var sid string
	h.waitFor(func() bool {
		sid, _ = activeRosterRow(h)
		row, ok := h.rosterEntry(sid)
		return ok && row.Activity == "failed"
	}, "first turn failed activity from real server")

	// /status must round-trip through the real op bridge and appear in the
	// transcript as a readable key:value summary.
	h.runes("/status")
	h.key("enter")
	h.waitFor(func() bool {
		s := h.screen()
		return strings.Contains(s, "entries:") && strings.Contains(s, "seq:")
	}, "/status readable server summary")
	if strings.Contains(h.screen(), "· · ") {
		t.Fatalf("duplicate notice prefix in /status output:\n%s", h.screen())
	}

	h.runes("second turn")
	h.key("enter")
	h.waitFor(func() bool {
		row, ok := h.rosterEntry(sid)
		return ok && row.Activity == "idle" && strings.Contains(h.screen(), "SECOND_TURN_OK")
	}, "recovery from failed back to idle with real reply")
}
