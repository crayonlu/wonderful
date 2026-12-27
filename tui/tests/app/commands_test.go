package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
)

func seedSession(h *harness, sid, title, cwd, activity string) {
	h.t.Helper()
	row := map[string]any{
		"sessionId": sid, "title": title, "cwd": cwd,
		"activity": activity, "modelId": "fake/model",
		"lastChangeUnixMs": h.clock.UnixMilli(),
	}
	h.rpc.mu.Lock()
	h.rpc.roster = append(h.rpc.roster, row)
	h.rpc.sessions = append(h.rpc.sessions, map[string]any{"sessionId": sid})
	h.rpc.mu.Unlock()
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
}

func TestAppSlashOpRoutingNeverSendsPrompt(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "slash-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/compact")
	if !strings.Contains(h.screen(), "/compact [c]") {
		t.Fatalf("live slash palette not shown:\n%s", h.screen())
	}
	h.runes(" focus on tests")
	h.key("enter")

	calls := h.rpc.opCalls("context.compact")
	if len(calls) != 1 {
		t.Fatalf("expected 1 context.compact op call, got %d", len(calls))
	}
	args, _ := json.Marshal(calls[0].Params["args"])
	if string(args) != `{"hint":"focus on tests"}` {
		t.Fatalf("op args = %s, want {\"hint\":\"focus on tests\"}", args)
	}
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("slash command leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "" {
		t.Fatalf("draft not consumed: %q", got)
	}
}

func TestAppSlashUIActions(t *testing.T) {
	t.Setenv("WF_THEME", "wonderful-night")
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("_com.wonderful/rewind/list", func(map[string]any) any {
			return map[string]any{"points": []map[string]any{
				{"entryId": 7, "createdAt": "2026-12-27T09:00:00Z", "numFileSnapshots": 2, "promptPreview": "first"},
			}, "canUndo": false}
		})
	})
	h.ready()
	seedSession(h, "s1", "ui-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	// toggle_vim
	h.runes("/vim-mode")
	h.key("enter")
	if !strings.Contains(h.screen(), "[VIM]") {
		t.Fatalf("toggle_vim did not switch to VIM:\n%s", h.screen())
	}
	h.runes("/vim-mode")
	h.key("enter")
	if !strings.Contains(h.screen(), "[SIMPLE]") {
		t.Fatalf("toggle_vim did not return to SIMPLE:\n%s", h.screen())
	}

	// /theme opens the four-theme picker; selecting wonderful-day applies it.
	h.runes("/theme")
	h.key("enter")
	if !strings.Contains(h.screen(), "Choose theme") {
		t.Fatalf("theme picker not shown:\n%s", h.screen())
	}
	h.key("down")
	h.key("enter")
	if !strings.Contains(h.screen(), "wonderful-day") {
		t.Fatalf("theme picker did not apply wonderful-day:\n%s", h.screen())
	}

	// open_dashboard
	h.runes("/dashboard")
	h.key("enter")
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("open_dashboard did not switch view: %v", h.m.State().View)
	}
	h.m.SelectSession("s1")

	// open_rewind
	h.runes("/rewind")
	h.key("enter")
	if h.rpc.callCount("_com.wonderful/rewind/list") != 1 {
		t.Fatalf("open_rewind did not call rewind/list")
	}
	if !strings.Contains(h.screen(), "Rewind — choose a checkpoint") {
		t.Fatalf("rewind picker not shown:\n%s", h.screen())
	}
	h.key("esc")

	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("UI actions leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
}

func TestAppSlashUnavailableOpNeverSendsPrompt(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.ops = []string{"op.list", "skill.list"}
	})
	h.ready()
	seedSession(h, "s1", "unavail", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/compact")
	if !strings.Contains(h.screen(), "[unavailable]") {
		t.Fatalf("unavailable op not greyed out in palette:\n%s", h.screen())
	}
	h.key("enter")
	if !strings.Contains(h.screen(), "WF0829") {
		t.Fatalf("missing unavailable notice:\n%s", h.screen())
	}
	if len(h.rpc.opCalls("context.compact")) != 0 || h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("unavailable op was sent: ops=%+v prompt=%+v",
			h.rpc.opCalls("context.compact"), h.rpc.callsOf("session/prompt"))
	}
}

func TestAppUnknownSlashPathGoesToPrompt(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "path-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/usr/local/bin/tool --help")
	h.key("enter")
	calls := h.rpc.callsOf("session/prompt")
	if len(calls) != 1 {
		t.Fatalf("path-like slash input should be sent as prompt, got %d calls", len(calls))
	}
	prompt, _ := calls[0].Params["prompt"].([]any)
	if len(prompt) == 0 || !strings.Contains(prompt[0].(map[string]any)["text"].(string), "/usr/local/bin/tool") {
		t.Fatalf("unexpected prompt params: %+v", calls[0].Params)
	}
}

func TestAppAtPaletteTabApplyAndPrompt(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("# hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "docs", "中文手册.md"), []byte("# 中文"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "at-session", ws, "idle")
	h.m.SelectSession("s1")

	h.runes("帮我看 @RE")
	if !strings.Contains(h.screen(), "@README.md") {
		t.Fatalf("@ palette not shown:\n%s", h.screen())
	}
	h.key("tab")
	if got := h.m.State().Sessions["s1"].Draft; got != "帮我看 @README.md" {
		t.Fatalf("Tab completion draft = %q, want 帮我看 @README.md", got)
	}
	h.key("enter")
	calls := h.rpc.callsOf("session/prompt")
	if len(calls) != 1 {
		t.Fatalf("expected 1 session/prompt, got %d", len(calls))
	}
	prompt := calls[0].Params["prompt"].([]any)
	if got := prompt[0].(map[string]any)["text"].(string); got != "帮我看 @README.md" {
		t.Fatalf("completed prompt = %q", got)
	}
}

func TestAppSlashPaletteSkillsAndSelection(t *testing.T) {
	h := newHarness(t, nil)
	h.rpc.mu.Lock()
	h.rpc.skills = []map[string]any{{
		"name": "review", "category": "code",
		"description": "Review the current diff",
	}}
	h.rpc.mu.Unlock()
	// Re-create the model with skill discovery enabled against the same server.
	t.Setenv("WF_TUI_SKILLS", "1")
	h.rebuild()
	h.ready()
	seedSession(h, "s1", "skills", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/rev")
	if !strings.Contains(h.screen(), "/review") || !strings.Contains(h.screen(), "[skill]") {
		t.Fatalf("skill not visible in slash palette:\n%s", h.screen())
	}
	h.key("tab")
	if got := h.m.State().Sessions["s1"].Draft; got != "/review" {
		t.Fatalf("Tab completion = %q, want /review", got)
	}
	h.key("esc")
	if got := h.m.State().Sessions["s1"].Draft; got != "/review" {
		t.Fatalf("Esc cleared the draft: %q", got)
	}

	// Up/Down selection then Enter executes the highlighted op.
	h.m.SelectSession("s1")
	for range "/review" {
		h.key("backspace")
	}
	h.runes("/status")
	h.key("up")
	h.key("down")
	h.key("enter")
	if len(h.rpc.opCalls("context.status")) != 1 {
		t.Fatalf("Enter did not execute /status op: %+v", h.rpc.opCalls("context.status"))
	}
}
