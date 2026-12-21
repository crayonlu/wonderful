package wfrun_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// compactConfig writes a config whose window forces compaction after two turns.
func compactConfig(t *testing.T, baseURL string) string {
	t.Helper()
	body := fmt.Sprintf(`[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = %q
model = "fake/model"
api_key_env = "WF_FAKE_KEY"

[plugins.options.context.compact]
window_tokens = 1200
compact_ratio = 0.5
tail_keep = 250
reserve_tokens = 100
prune_protect_tokens = 80
prune_protect_turns = 1
prune_min_reclaim = 10
summary_model = "fake/model"
`, baseURL)
	path := filepath.Join(t.TempDir(), "wf.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func bigFile(t *testing.T, dir, name, marker string, lines int) string {
	t.Helper()
	var b strings.Builder
	for i := range lines {
		fmt.Fprintf(&b, "%s line %d\n", marker, i)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// AC-2 end to end: after compaction the next request keeps the first user
// message byte-for-byte, carries the summary, and drops the pruned prefix.
func TestRunCompactsAndKeepsPrefix(t *testing.T) {
	ws := t.TempDir()
	oldPath := bigFile(t, ws, "old.txt", "OLD_OBSERVATION", 40)
	newPath := bigFile(t, ws, "new.txt", "NEW_OBSERVATION", 40)

	call1 := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "read", `{"path":`+quotePath(oldPath)+`}`))
	call2 := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "read", `{"path":`+quotePath(newPath)+`}`))
	summary := wftestkit.TextStep(wftestkit.SSEOpenAIText("## Goal\n\nSUMMARY_MARKER keep going", "stop", nil))
	final := wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil))
	p := wftestkit.StartFakeProvider(t, call1, call2, summary, final)

	cfg := compactConfig(t, p.BaseURL())
	sandboxEnv(t, cfg)
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_WORKSPACE", ws)
	t.Setenv("WF_SESSION_ID", "compact")

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "compact")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "do the work", SessionID: "compact"}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	bodies := p.Bodies()
	if len(bodies) != 4 {
		t.Fatalf("requests = %d, want 4 (2 turns + summary + final)", len(bodies))
	}

	// The head user message is byte-identical between the first and last request.
	first := requestMessages(t, bodies[0])
	last := requestMessages(t, bodies[3])
	if len(last) == 0 {
		t.Fatal("last request has no messages")
	}
	if got, want := mustJSON(t, last[0]), mustJSON(t, first[0]); got != want {
		t.Fatalf("first message changed:\n%s\n%s", got, want)
	}
	if !strings.Contains(bodies[3], "SUMMARY_MARKER") {
		t.Fatalf("summary missing from the last request:\n%s", bodies[3])
	}
	if strings.Contains(bodies[3], "OLD_OBSERVATION") {
		t.Fatalf("pruned prefix leaked into the last request:\n%s", bodies[3])
	}

	// The compaction is durable.
	mgr, err := wfdurable.OpenManager(os.Getenv("WF_SESSION_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	sess, err := mgr.Open("compact")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range sess.Entries(wfdurable.RootConversationID) {
		if e.Kind == wfdurable.KindCompaction {
			found = true
		}
	}
	if !found {
		t.Fatal("no compaction entry in the session")
	}
}

func requestMessages(t *testing.T, body string) []json.RawMessage {
	t.Helper()
	var req struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("request body: %v", err)
	}
	return req.Messages
}

func mustJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("message: %v", err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}
