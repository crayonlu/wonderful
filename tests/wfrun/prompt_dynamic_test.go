package wfrun_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// Real wfrun.Run path with an on-disk TOML config: memory reaches the dynamic
// message, system prompt stays byte-identical and carries no duplicate tool
// text, and repeated runs do not pile up <runtime-context> blocks.
func TestRunInjectsMemoryAndDeduplicatesDynamicContext(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("one", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("two", "stop", nil)))
	cfgPath := writeConfig(t, p.BaseURL())
	sandboxEnv(t, cfgPath)
	t.Setenv("WF_SESSION_ID", "dyn")

	memRoot := filepath.Join(t.TempDir(), "mem")
	if err := os.MkdirAll(filepath.Join(memRoot, "user"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memRoot, "user", "MEMORY.md"), []byte("- prefer ripgrep over grep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_MEMORY_ROOT", memRoot)

	for i, prompt := range []string{"task one", "task two"} {
		var out bytes.Buffer
		w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "dyn")
		if _, err := run(t, wfcli.HeadlessRequest{Prompt: prompt, SessionID: "dyn"}, w); err != nil {
			t.Fatal(err)
		}
		_ = i
	}

	bodies := p.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("requests = %d", len(bodies))
	}
	var r0, r1 struct {
		System   string `json:"system"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &r0); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(bodies[1]), &r1); err != nil {
		t.Fatal(err)
	}

	if len(r1.Tools) == 0 {
		t.Fatal("native tools missing on wire")
	}
	if r0.Messages[0].Role != "system" || r1.Messages[0].Role != "system" {
		t.Fatalf("expected system at index 0: %+v %+v", r0.Messages[0], r1.Messages[0])
	}
	if strings.Contains(r1.Messages[0].Content, "## Tools") {
		t.Fatalf("system prompt duplicates tool schemas as text: %s", r1.Messages[0].Content)
	}
	if r0.Messages[0].Content != r1.Messages[0].Content {
		t.Fatal("system message changed across runs")
	}

	if !strings.Contains(string(bodies[0]), "prefer ripgrep over grep") {
		t.Fatalf("memory did not reach first request despite TOML config: %s", bodies[0])
	}
	if strings.Count(bodies[1], `\u003cruntime-context\u003e`) != 1 {
		t.Fatalf("stale runtime-context accumulated across runs: %s", bodies[1])
	}
	var lastUser string
	for _, m := range r1.Messages {
		if m.Role == "user" {
			lastUser = m.Content
		}
	}
	if lastUser != "task two" {
		t.Fatalf("last user message = %q, want the real latest prompt", lastUser)
	}
}
