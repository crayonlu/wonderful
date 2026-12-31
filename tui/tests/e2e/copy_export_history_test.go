package e2e_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPTYE2EScrollbackCopyAtDesktopAndPhone(t *testing.T) {
	for _, sz := range []struct{ cols, rows int }{{215, 59}, {40, 20}} {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, sseOpenAIText("COPY_PTY_OK"))
			})
			defer sse.Close()
			srv := startServer(t, sse.URL)
			ui := startTUI(t, sz.cols, sz.rows, srv)
			waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
			sendKeys(t, ui, "n")
			waitScreen(t, ui, "Ask wonderful", 10*time.Second)
			sendKeys(t, ui, "copy please\r")
			waitScreen(t, ui, "COPY_PTY_OK", 20*time.Second)
			waitGone(t, ui, "Working…", 15*time.Second)
			sendKeys(t, ui, "\t")
			sendKeys(t, ui, "y")
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				s := ui.Screen()
				if strings.Contains(s, "Copied") || strings.Contains(s, "clipboard") {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			s := ui.Screen()
			if !strings.Contains(s, "Copied") && !strings.Contains(s, "clipboard") {
				t.Fatalf("scrollback y produced no copy notice at %dx%d:\n%s", sz.cols, sz.rows, s)
			}
			assertViewportClean(t, ui, sz.cols, sz.rows)
		})
	}
}

func TestPTYE2EExportWritesFile(t *testing.T) {
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText("EXPORT_PTY_OK"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	ui := startTUI(t, 215, 59, srv)
	waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
	sendKeys(t, ui, "n")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "export please\r")
	waitScreen(t, ui, "EXPORT_PTY_OK", 20*time.Second)
	waitGone(t, ui, "Working…", 15*time.Second)
	sendKeys(t, ui, "/export\r")
	waitScreen(t, ui, "Exported", 5*time.Second)
	body, err := os.ReadFile(filepath.Join(srv.ws, "wonderful-export.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "EXPORT_PTY_OK") || !strings.Contains(string(body), "export please") {
		t.Fatalf("export file missing transcript:\n%s", body)
	}
	assertViewportClean(t, ui, 215, 59)
}

func TestPTYE2EHistoryPanelOnPhone(t *testing.T) {
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText("HIST_PTY_OK"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	ui := startTUI(t, 40, 20, srv)
	waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
	sendKeys(t, ui, "n")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "history please\r")
	waitScreen(t, ui, "HIST_PTY_OK", 20*time.Second)
	waitGone(t, ui, "Working…", 15*time.Second)
	sendKeys(t, ui, "\x1b[A")
	waitScreen(t, ui, "Prompt history", 5*time.Second)
	assertViewportClean(t, ui, 40, 20)
}
