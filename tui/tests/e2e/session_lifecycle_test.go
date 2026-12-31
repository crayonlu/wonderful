package e2e_test

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPTYE2EDeleteCommandDoesNotPrompt(t *testing.T) {
	for _, sz := range []struct{ cols, rows int }{{ptyCols, ptyRows}, {215, 59}, {40, 20}} {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, sseOpenAIText("DELETE_LEAKED_TO_MODEL"))
			})
			defer sse.Close()
			srv := startServer(t, sse.URL)
			ui := startTUI(t, sz.cols, sz.rows, srv)

			waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
			sendKeys(t, ui, "n")
			waitScreen(t, ui, "Ask wonderful", 10*time.Second)

			sendKeys(t, ui, "/delete\r")
			waitScreen(t, ui, "Type /delete again to confirm", 5*time.Second)
			if strings.Contains(ui.Screen(), "› /delete") {
				t.Fatalf("/delete leaked into the user transcript:\n%s", ui.Screen())
			}
			if strings.Contains(ui.Screen(), "DELETE_LEAKED_TO_MODEL") {
				t.Fatalf("/delete reached the model:\n%s", ui.Screen())
			}

			sendKeys(t, ui, "/delete\r")
			waitScreen(t, ui, "wonderful / Dashboard", 8*time.Second)
			if strings.Contains(ui.Screen(), "› /delete") {
				t.Fatalf("confirmed /delete leaked into the user transcript:\n%s", ui.Screen())
			}
			if strings.Contains(ui.Screen(), "DELETE_LEAKED_TO_MODEL") {
				t.Fatalf("confirmed /delete reached the model:\n%s", ui.Screen())
			}
			assertViewportClean(t, ui, sz.cols, sz.rows)
		})
	}
}

func TestPTYE2EUnknownSlashDoesNotPrompt(t *testing.T) {
	for _, sz := range []struct{ cols, rows int }{{215, 59}, {40, 20}} {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, sseOpenAIText("UNKNOWN_SLASH_LEAKED"))
			})
			defer sse.Close()
			srv := startServer(t, sse.URL)
			ui := startTUI(t, sz.cols, sz.rows, srv)

			waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
			sendKeys(t, ui, "n")
			waitScreen(t, ui, "Ask wonderful", 10*time.Second)

			sendKeys(t, ui, "/not-a-real-command\r")
			waitScreen(t, ui, "Unknown command", 5*time.Second)
			if strings.Contains(ui.Screen(), "UNKNOWN_SLASH_LEAKED") {
				t.Fatalf("unknown slash reached the model:\n%s", ui.Screen())
			}
			assertViewportClean(t, ui, sz.cols, sz.rows)
		})
	}
}

func TestPTYE2ELiveForkAndSlashGuards(t *testing.T) {
	base, key := os.Getenv("WF_LIVE_BASE_URL"), os.Getenv("WF_LIVE_API_KEY")
	if base == "" || key == "" {
		t.Skip("set WF_LIVE_BASE_URL and WF_LIVE_API_KEY to run live fork/slash probe")
	}
	model := os.Getenv("WF_LIVE_MODEL")
	srv := startServerWithEnv(t, func(home string) map[string]string {
		env := isolatedEnvMap(home, "")
		env["OPENAI_API_KEY"] = key
		env["OPENAI_BASE_URL"] = base
		if model != "" {
			env["WF_MODEL"] = model
		}
		return env
	})
	ui := startTUI(t, 215, 59, srv)
	waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
	sendKeys(t, ui, "n")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)

	sendKeys(t, ui, "Reply with exactly FORK_SRC_OK\r")
	waitScreen(t, ui, "Working…", 15*time.Second)
	waitGone(t, ui, "Working…", 90*time.Second)
	waitScreen(t, ui, "FORK_SRC_OK", 5*time.Second)

	sendKeys(t, ui, "/not-a-real-command\r")
	waitScreen(t, ui, "Unknown command", 5*time.Second)
	if strings.Contains(ui.Screen(), "› /not-a-real-command") {
		t.Fatalf("unknown slash leaked into transcript:\n%s", ui.Screen())
	}

	sendKeys(t, ui, "/fork\r")
	waitScreen(t, ui, "FORK_SRC_OK", 15*time.Second)
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "\x1c")
	waitScreen(t, ui, "wonderful / Dashboard", 8*time.Second)
	waitScreen(t, ui, "2 idle", 8*time.Second)
	assertViewportClean(t, ui, 215, 59)
}
