package e2e_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/textutil"
)

func TestPTYE2EThinkingVisibleAtDesktopAndPhone(t *testing.T) {
	for _, sz := range []struct{ cols, rows int }{{215, 59}, {40, 20}} {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, sseOpenAIReasoningThenText("THINK_TOKEN_OK", "THINK_REPLY_OK"))
			})
			defer sse.Close()
			srv := startServer(t, sse.URL)
			ui := startTUI(t, sz.cols, sz.rows, srv)
			waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
			sendKeys(t, ui, "n")
			waitScreen(t, ui, "Ask wonderful", 10*time.Second)
			sendKeys(t, ui, "think then reply\r")
			waitScreen(t, ui, "THINK_REPLY_OK", 20*time.Second)
			waitGone(t, ui, "Working…", 15*time.Second)
			screen := ui.Screen()
			if !strings.Contains(screen, "thinking") && !strings.Contains(screen, "THINK_TOKEN_OK") {
				t.Fatalf("thinking not visible at %dx%d:\n%s", sz.cols, sz.rows, screen)
			}
			assertViewportClean(t, ui, sz.cols, sz.rows)
		})
	}
}

func TestPTYE2EModelPickerWiderOnDesktop(t *testing.T) {
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText("PICKER_OK"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	ui := startTUI(t, 215, 59, srv)
	waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
	sendKeys(t, ui, "n")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "/model\r")
	waitScreen(t, ui, "Choose model", 8*time.Second)
	screen := ui.Screen()
	width := 0
	for _, line := range strings.Split(screen, "\n") {
		if i := strings.Index(line, "╭"); i >= 0 {
			if j := strings.LastIndex(line, "╮"); j > i {
				width = textutil.Width(line[i : j+len("╮")])
				break
			}
		}
	}
	if width <= 84 {
		t.Fatalf("desktop model picker width = %d, want > 84:\n%s", width, screen)
	}
	if width > 211 {
		t.Fatalf("desktop model picker overflow width = %d:\n%s", width, screen)
	}
	assertViewportClean(t, ui, 215, 59)
}
