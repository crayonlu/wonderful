package server_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

// TestServerRosterBroadcastsContextPercentAndGitBranch drives a real turn with
// authoritative provider usage and a real .git/HEAD, then asserts the
// roster/changed notification carries both telemetry fields (0835 AC-3).
func TestServerRosterBroadcastsContextPercentAndGitBranch(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop",
			&wftestkit.Usage{Input: 60_000, Output: 2_000, Total: 62_000})),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	c.mustCall("_com.wonderful/roster/subscribe", map[string]any{})

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/feature/telemetry\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(repo, "subdir")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	created := decode[struct {
		SessionID string `json:"sessionId"`
	}](t, c.mustCall("session/new", map[string]any{"cwd": cwd}))
	if created.SessionID == "" {
		t.Fatal("session/new returned no sessionId")
	}
	sid := created.SessionID

	if _, perr := c.call("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")}); perr != nil {
		t.Fatalf("session/prompt: %+v", perr)
	}

	var found map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range c.all() {
			if n["method"] != "_com.wonderful/roster/changed" {
				continue
			}
			params, _ := n["params"].(map[string]any)
			ups, _ := params["upserted"].([]any)
			for _, u := range ups {
				m, _ := u.(map[string]any)
				if m["sessionId"] != sid {
					continue
				}
				pct, ok := m["contextPercent"].(float64)
				if ok && pct >= 1 && pct <= 100 && m["gitBranch"] == "feature/telemetry" {
					found = m
					break
				}
			}
			if found != nil {
				break
			}
		}
		if found != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if found == nil {
		t.Fatalf("roster/changed never carried real contextPercent and gitBranch for %s", sid)
	}
	if got := found["contextPercent"]; got != float64(31) {
		t.Fatalf("contextPercent = %v, want 31 (62000/200000)", got)
	}
	e, ok := findRosterEntry(t, h.srv, sid)
	if !ok || e.ContextPercent != 31 || e.GitBranch != "feature/telemetry" {
		t.Fatalf("roster entry = %+v (ok=%v), want contextPercent=31 gitBranch=feature/telemetry", e, ok)
	}
}
