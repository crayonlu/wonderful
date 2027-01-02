package e2e_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestPTYE2EDashboardNewPromptResumeQuit exercises the daily loop on a real
// 120x36 PTY against a real wf-server: Dashboard -> n -> prompt -> reply ->
// Ctrl+R resume (no duplicate transcript) -> session /quit (issue 0857).
func TestPTYE2EDashboardNewPromptResumeQuit(t *testing.T) {
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText("TURN_1_OK"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	ui := startTUI(t, ptyCols, ptyRows, srv)

	waitScreen(t, ui, "Start a task", 10*time.Second)
	sendKeys(t, ui, "\x0e")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "only once\r")
	waitScreen(t, ui, "TURN_1_OK", 15*time.Second)

	// Ctrl+R opens the resume picker; Enter reloads the current session.
	sendKeys(t, ui, "\x12")
	waitScreen(t, ui, "Resume session", 8*time.Second)
	sendKeys(t, ui, "\r")
	waitGone(t, ui, "Resume session", 8*time.Second)

	// Replay is asynchronous: keep sampling until the screen is stable so a
	// late duplicate turn is caught (0858 / AC-0858-2). The header also carries
	// the auto-title, so count the transcript's "▎ only once" user line.
	waitStable(t, ui, func() bool {
		return countOccurrences(ui, "TURN_1_OK") == 1 && countOccurrences(ui, "▎ only once") == 1
	}, 700*time.Millisecond, 6*time.Second, "single copy of resumed transcript")
	if n := countOccurrences(ui, "TURN_1_OK"); n != 1 {
		t.Fatalf("resume duplicated assistant reply: %d copies\n%s", n, ui.Screen())
	}
	if n := countOccurrences(ui, "▎ only once"); n != 1 {
		t.Fatalf("resume duplicated user prompt: %d copies\n%s", n, ui.Screen())
	}

	// /quit inside the session exits the real binary (AC-0857-2).
	sendKeys(t, ui, "/quit\r")
	waitExit(t, ui, 8*time.Second)
}

// TestPTYE2EFailureRecoveryClearsErrorBanner verifies that a provider 500 on
// turn one followed by a successful turn two removes the failure ribbon (0860).
func TestPTYE2EFailureRecoveryClearsErrorBanner(t *testing.T) {
	var failFirstTurn atomic.Bool
	failFirstTurn.Store(true)
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		if failFirstTurn.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"upstream failure"}`)
			return
		}
		writeSSE(w, sseOpenAIText("RECOVER_OK"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	ui := startTUI(t, ptyCols, ptyRows, srv)

	waitScreen(t, ui, "Start a task", 10*time.Second)
	sendKeys(t, ui, "\x0e")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "first turn\r")
	waitScreen(t, ui, "! error:", 12*time.Second)
	failFirstTurn.Store(false)

	sendKeys(t, ui, "second turn\r")
	waitScreen(t, ui, "RECOVER_OK", 15*time.Second)
	// Poll for a stable clean screen; a stale ribbon must fail the test.
	waitStable(t, ui, func() bool {
		return !strings.Contains(ui.Screen(), "! error:")
	}, 600*time.Millisecond, 6*time.Second, "error ribbon cleared after recovery")
	if strings.Contains(ui.Screen(), "! error:") {
		t.Fatalf("error banner survived successful recovery:\n%s", ui.Screen())
	}
}

// TestPTYE2EPermissionApproveDismissesModal verifies the real permission modal
// shows the target path, Enter approves it, the modal closes, and the tool
// writes the file (issue 0857 / AC-0857-4).
func TestPTYE2EPermissionApproveDismissesModal(t *testing.T) {
	var targetRef atomic.Pointer[string]
	var hits atomic.Int64
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			args := fmt.Sprintf(`{"path":%q,"content":"written-by-tool"}`, *targetRef.Load())
			writeSSE(w, sseOpenAIToolCall("call_pty_approve", "write", args))
			return
		}
		writeSSE(w, sseOpenAIText("DONE_WRITING"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	target := filepath.Join(srv.ws, "notes.txt")
	targetRef.Store(&target)
	ui := startTUI(t, ptyCols, ptyRows, srv)

	waitScreen(t, ui, "Start a task", 10*time.Second)
	sendKeys(t, ui, "\x0e")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "write notes\r")
	waitScreen(t, ui, "Permission required", 12*time.Second)
	waitScreen(t, ui, target, 5*time.Second)

	sendKeys(t, ui, "\r") // approve
	waitGone(t, ui, "Permission required", 10*time.Second)
	waitScreen(t, ui, "DONE_WRITING", 12*time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if body, err := os.ReadFile(target); err == nil && string(body) == "written-by-tool" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	body, err := os.ReadFile(target)
	t.Fatalf("approved tool did not write %q: body=%q err=%v\nscreen:\n%s", target, body, err, ui.Screen())
}

// TestPTYE2EDashboardSlashQuitExits verifies the Ctrl+\\ -> Dashboard -> /quit
// exit path on a real PTY (issue 0859 / AC-0859-3); a regression turns /quit
// into a roster search and leaves the process alive.
func TestPTYE2EDashboardSlashQuitExits(t *testing.T) {
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText("DASH_QUIT_OK"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	ui := startTUI(t, ptyCols, ptyRows, srv)

	waitScreen(t, ui, "Start a task", 10*time.Second)
	sendKeys(t, ui, "\x0e")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "\x1c") // Ctrl+\ back to Dashboard
	waitScreen(t, ui, "Start a task", 8*time.Second)
	sendKeys(t, ui, "/quit\r")
	waitExit(t, ui, 8*time.Second)
}
