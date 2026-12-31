package wfrun_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func TestHeadlessStreamJSONIncludesThinkingDelta(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIReasoningThenText("plan the answer", "THINK_REPLY", "stop", nil)))

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("WF_HOME", filepath.Join(home, ".wonderful"))
	t.Setenv("WF_CONFIG", "")
	t.Setenv("WF_NO_AUTODISCOVER", "")
	t.Setenv("OPENAI_API_KEY", "test")
	t.Setenv("OPENAI_BASE_URL", p.BaseURL())
	t.Setenv("WF_SESSION_DIR", filepath.Join(t.TempDir(), "sessions"))
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(t.TempDir(), "credentials.toml"))
	t.Setenv("WF_USAGE_LEDGER", filepath.Join(t.TempDir(), "usage.sqlite"))
	t.Setenv("WF_WORKSPACE", t.TempDir())
	t.Setenv("WF_HOOKS_CONFIG", "")
	t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
	for _, k := range []string{
		"ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY",
		"OPENROUTER_API_KEY", "XAI_API_KEY", "OLLAMA_HOST", "WF_MODEL",
	} {
		t.Setenv(k, "")
	}
	wfprovider.ResetModelsForTest()
	defer wfprovider.ResetModelsForTest()

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatStreamJSON, &out, "s-think")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := wfrun.Run(ctx, wfcli.HeadlessRequest{Prompt: "hi", SessionID: "s-think", Sink: w})
	if err != nil {
		t.Fatalf("wfrun.Run = %v", err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	if _, err := w.Result(wfheadless.StopReasonFromExit(resp.Exit), resp.Usage); err != nil {
		t.Fatal(err)
	}
	var sawThink bool
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, line)
		}
		if m["type"] == "thinking_delta" {
			if m["text"] != "plan the answer" {
				t.Fatalf("thinking_delta = %v", m)
			}
			sawThink = true
		}
		if m["type"] == "run_result" && m["text"] != "THINK_REPLY" {
			t.Fatalf("run_result text = %v", m["text"])
		}
	}
	if !sawThink {
		t.Fatalf("stream-json missing thinking_delta:\n%s", out.String())
	}
}
