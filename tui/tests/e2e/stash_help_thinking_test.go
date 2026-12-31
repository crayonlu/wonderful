package e2e_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPTYE2EPromptStashAtDesktopAndPhone(t *testing.T) {
	for _, sz := range []struct{ cols, rows int }{{215, 59}, {40, 20}} {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, sseOpenAIText("STASH_OK"))
			})
			defer sse.Close()
			srv := startServer(t, sse.URL)
			ui := startTUI(t, sz.cols, sz.rows, srv)
			waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
			sendKeys(t, ui, "n")
			waitScreen(t, ui, "Ask wonderful", 10*time.Second)
			sendKeys(t, ui, "STASH_DRAFT_OK")
			waitScreen(t, ui, "STASH_DRAFT_OK", 5*time.Second)
			sendKeys(t, ui, "\x13")
			waitScreen(t, ui, "Stashed", 5*time.Second)
			if strings.Contains(ui.Screen(), "STASH_DRAFT_OK") {
				t.Fatalf("stashed draft still on screen at %dx%d:\n%s", sz.cols, sz.rows, ui.Screen())
			}
			sendKeys(t, ui, "\x13")
			waitScreen(t, ui, "STASH_DRAFT_OK", 5*time.Second)
			assertViewportClean(t, ui, sz.cols, sz.rows)
		})
	}
}

func TestPTYE2EHelpFilterOnPhone(t *testing.T) {
	sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, sseOpenAIText("HELP_OK"))
	})
	defer sse.Close()
	srv := startServer(t, sse.URL)
	ui := startTUI(t, 40, 20, srv)
	waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
	sendKeys(t, ui, "n")
	waitScreen(t, ui, "Ask wonderful", 10*time.Second)
	sendKeys(t, ui, "?")
	waitScreen(t, ui, "Keybindings", 5*time.Second)
	sendKeys(t, ui, "stash")
	waitScreen(t, ui, "Filter: stash", 5*time.Second)
	waitScreen(t, ui, "Prompt Editor", 5*time.Second)
	if strings.Contains(ui.Screen(), "Simple vs Vim") {
		t.Fatalf("phone help filter still shows unrelated rows:\n%s", ui.Screen())
	}
	assertViewportClean(t, ui, 40, 20)
}

func TestPTYE2EThinkingExpandRevealsTail(t *testing.T) {
	reason := "THINK_HEAD " + strings.Repeat("reasoning ", 30) + "THINK_TAIL_OK"
	for _, sz := range []struct{ cols, rows int }{{215, 59}, {40, 20}} {
		sz := sz
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			sse := newFakeSSE(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, sseOpenAIReasoningThenText(reason, "THINK_EXPAND_OK"))
			})
			defer sse.Close()
			srv := startServer(t, sse.URL)
			ui := startTUI(t, sz.cols, sz.rows, srv)
			waitScreen(t, ui, "wonderful / Dashboard", 10*time.Second)
			sendKeys(t, ui, "n")
			waitScreen(t, ui, "Ask wonderful", 10*time.Second)
			sendKeys(t, ui, "expand thinking\r")
			waitScreen(t, ui, "THINK_EXPAND_OK", 20*time.Second)
			waitGone(t, ui, "Working…", 15*time.Second)
			if strings.Contains(ui.Screen(), "TAIL_OK") {
				t.Fatalf("collapsed thinking already showed tail at %dx%d:\n%s", sz.cols, sz.rows, ui.Screen())
			}
			sendKeys(t, ui, "\t")
			sendKeys(t, ui, "\x05")
			waitScreen(t, ui, "TAIL_OK", 5*time.Second)
			assertViewportClean(t, ui, sz.cols, sz.rows)
		})
	}
}
