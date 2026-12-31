package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/app"
)

func TestScrollbackYCopiesLastAssistant(t *testing.T) {
	var copied []string
	h := newHarnessWithConfig(t, nil, func(cfg *app.Config) {
		cfg.CopyFunc = func(s string) error {
			copied = append(copied, s)
			return nil
		}
	})
	h.ready()
	seedSession(h, "s1", "copy-session", "/tmp", "idle")
	notifyText(h, "s1", "COPY_BLOCK_OK", 1)
	h.m.SelectSession("s1")
	h.runes("keep draft")
	h.key("esc")
	h.key("y")
	if len(copied) != 1 || copied[0] != "COPY_BLOCK_OK" {
		t.Fatalf("copied = %q", copied)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "keep draft" {
		t.Fatalf("scrollback y changed draft to %q", got)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("y leaked to session/prompt")
	}
}

func TestExportWritesMarkdownWithoutPrompt(t *testing.T) {
	dir := t.TempDir()
	h := newHarnessWithConfig(t, nil, func(cfg *app.Config) { cfg.Cwd = dir })
	h.ready()
	seedSession(h, "s1", "export-session", dir, "idle")
	notifyUserText(h, "s1", "export this", 1)
	notifyText(h, "s1", "EXPORT_REPLY_OK", 2)
	h.m.SelectSession("s1")
	h.runes("/export")
	h.key("enter")
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("/export leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
	body, err := os.ReadFile(filepath.Join(dir, "wonderful-export.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "EXPORT_REPLY_OK") || !strings.Contains(string(body), "export this") {
		t.Fatalf("export body missing transcript:\n%s", body)
	}
}

func TestEmptyPromptUpOpensHistoryPanel(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/prompt", func(map[string]any) any {
			return map[string]any{"stopReason": "end_turn"}
		})
	})
	h.ready()
	seedSession(h, "s1", "history-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("HISTORY_ITEM_OK")
	h.key("enter")
	h.key("up")
	screen := h.screen()
	if !strings.Contains(screen, "Prompt history") || !strings.Contains(screen, "HISTORY_ITEM_OK") {
		t.Fatalf("history panel missing:\n%s", screen)
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Prompt history") {
		t.Fatalf("Esc did not close history panel:\n%s", h.screen())
	}
}
