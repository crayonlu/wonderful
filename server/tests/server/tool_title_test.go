package server_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

func TestToolCallTitlePrefersPathAndCommand(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"read", `{"path":"internal/app.go"}`, "internal/app.go"},
		{"write", `{"path":"/tmp/a.txt","content":"x"}`, "/tmp/a.txt"},
		{"edit", `{"path":"main.go"}`, "main.go"},
		{"run_shell", `{"command":"go test ./..."}`, "go test ./..."},
		{"run_shell", `{"command":"echo one\necho two"}`, "echo one"},
		{"grep", `{"pattern":"TODO","path":"server"}`, "grep TODO server"},
		{"glob", `{"pattern":"**/*.go"}`, "glob **/*.go"},
		{"run_shell", ``, "run_shell"},
		{"", ``, "tool"},
	}
	for _, tc := range cases {
		got := app.ToolCallTitle(tc.name, json.RawMessage(tc.raw))
		if got != tc.want {
			t.Errorf("ToolCallTitle(%q, %s) = %q, want %q", tc.name, tc.raw, got, tc.want)
		}
	}
}

func TestLiveToolCallTitleUsesDurableCommandSummary(t *testing.T) {
	cmd := `{"command":"echo title-ok"}`
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("sh-title", "run_shell", cmd)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "tool-title")
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("run echo")})

	var title string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range c.all() {
			_, u := sessionUpdateOf(n)
			if u == nil || u["sessionUpdate"] != "tool_call" || u["toolCallId"] != "sh-title" {
				continue
			}
			title, _ = u["title"].(string)
		}
		if title != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if title != "echo title-ok" {
		t.Fatalf("live tool_call title = %q, want echo title-ok", title)
	}
}

func TestLiveToolCallWithoutArgsKeepsToolNameNotCallID(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "tool-title-fallback")
	h.srv.Hub().PublishAgent(sid, wfcore.ToolStarted{Gen: 1, ID: "opaque-call-id", Name: "run_shell"})
	n := c.waitFor(5*time.Second, func(n map[string]any) bool {
		return updateKind(n) == "tool_call"
	})
	if n == nil {
		t.Fatal("tool_call never arrived")
	}
	_, u := sessionUpdateOf(n)
	if u["title"] != "run_shell" {
		t.Fatalf("title = %v, want run_shell (never the opaque call id)", u["title"])
	}
	if u["title"] == "opaque-call-id" || u["title"] == "" {
		t.Fatalf("title leaked opaque id or empty: %+v", u)
	}
}
