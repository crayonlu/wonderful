package e2e_test

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/pty"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// sizeMatrix covers real desktop (215x59), split pane (63x55), standard 80x24,
// phone portrait (40x20), Termux (48x28) and phone landscape (72x22) (0862).
var sizeMatrix = []struct {
	cols, rows int
}{
	{215, 59},
	{63, 55},
	{80, 24},
	{40, 20},
	{48, 28},
	{72, 22},
}

// matrixReply embeds a Markdown heading, a fenced code block and a trailing
// marker so a leaked fence or truncated tail is visible at any viewport size.
func matrixReply(marker string) string {
	return fmt.Sprintf("## Result\n\n```go\nfmt.Println(1)\n```\n\n**%s**\n", marker)
}

func assertViewportClean(t *testing.T, ui pty.Session, cols, rows int) {
	t.Helper()
	screen := ui.Screen()
	if strings.Contains(ui.Screen(), "panic:") || strings.Contains(ui.Screen(), "runtime error:") {
		t.Fatalf("TUI panicked at %dx%d:\n%s", cols, rows, screen)
	}
	grid := ui.Grid()
	if len(grid) != rows {
		t.Fatalf("grid rows = %d, want %d at %dx%d", len(grid), rows, cols, rows)
	}
	for y, row := range grid {
		if len(row) > cols {
			t.Fatalf("row %d width = %d, want <= %d:\n%s", y, len(row), cols, screen)
		}
	}
	for y, line := range strings.Split(screen, "\n") {
		if w := textutil.Width(line); w > cols {
			t.Fatalf("screen row %d display width = %d, want <= %d:\n%s", y, w, cols, screen)
		}
	}
	// Both the boxed composer (0854) and its plain fallback carry the › prompt
	// prefix; losing it means the viewport squeezed out the input control.
	if !strings.Contains(screen, "› ") {
		t.Fatalf("composer missing at %dx%d:\n%s", cols, rows, screen)
	}
	if !strings.Contains(screen, "╭") && !strings.Contains(screen, "─") {
		t.Fatalf("composer divider missing at %dx%d:\n%s", cols, rows, screen)
	}
}

// runMatrixTurn drives one real wf-tui + wf-server pair at cols x rows through
// Dashboard -> n -> prompt -> idle reply, then checks viewport invariants.
func runMatrixTurn(t *testing.T, cols, rows int, srv *e2eServer, prompt, marker string, timeout time.Duration) {
	t.Helper()
	ui := startTUI(t, cols, rows, srv)
	waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
	sendKeys(t, ui, "n")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, prompt+"\r")
	waitScreen(t, ui, marker, timeout)
	waitGone(t, ui, "Working…", 15*time.Second)
	waitGone(t, ui, "interrupt", 15*time.Second)
	waitStable(t, ui, func() bool {
		s := ui.Screen()
		return strings.Contains(s, marker) && !strings.Contains(s, "Working…")
	}, 400*time.Millisecond, 8*time.Second, "idle assistant reply")
	if strings.Contains(ui.Screen(), "```") {
		t.Fatalf("markdown fence leaked after idle at %dx%d:\n%s", cols, rows, ui.Screen())
	}
	// Type a short draft without submitting: the composer must still be present
	// and accepting keystrokes at every viewport size.
	sendKeys(t, ui, "PING")
	waitScreen(t, ui, "› PING▏", 5*time.Second)
	assertViewportClean(t, ui, cols, rows)
}

// TestPTYE2ESizeMatrixRender verifies real PTY prompt/reply rendering at
// desktop, split-pane and phone viewports, including Markdown fence cleanup and
// composer survival (AC-0862-1, AC-0862-2).
func TestPTYE2ESizeMatrixRender(t *testing.T) {
	for _, sz := range sizeMatrix {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			marker := fmt.Sprintf("MATRIX_%dx%d_OK", sz.cols, sz.rows)
			reply := matrixReply(marker)
			sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, sseOpenAIText(reply))
			})
			defer sse.Close()
			srv := startServer(t, sse.URL)
			runMatrixTurn(t, sz.cols, sz.rows, srv, "show matrix result", marker, 20*time.Second)
		})
	}
}

// TestPTYE2ELiveGatewayRender runs the same real-binary render path against a
// live OpenAI-compatible gateway when WF_LIVE_BASE_URL and WF_LIVE_API_KEY are
// set; WF_LIVE_MODEL optionally selects a remote model id (AC-0862-3).
func TestPTYE2ELiveGatewayRender(t *testing.T) {
	base, key := os.Getenv("WF_LIVE_BASE_URL"), os.Getenv("WF_LIVE_API_KEY")
	if base == "" || key == "" {
		t.Skip("set WF_LIVE_BASE_URL and WF_LIVE_API_KEY to run live gateway render")
	}
	model := os.Getenv("WF_LIVE_MODEL")
	for _, sz := range []struct{ cols, rows int }{{120, 36}, {40, 20}} {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			srv := startServerWithEnv(t, func(home string) map[string]string {
				env := isolatedEnvMap(home, "")
				env["OPENAI_API_KEY"] = key
				env["OPENAI_BASE_URL"] = base
				if model != "" {
					env["WF_MODEL"] = model
				}
				return env
			})
			runMatrixTurn(t, sz.cols, sz.rows, srv,
				"Reply with exactly LIVE_OK", "LIVE_OK", 90*time.Second)
		})
	}
}
