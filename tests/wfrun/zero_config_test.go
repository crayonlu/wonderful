package wfrun_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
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

// TestZeroConfigRunWithOpenAIEnvVars proves a real turn needs only standard
// OpenAI env vars: no config.toml, no wf init, no credential file.
func TestZeroConfigRunWithOpenAIEnvVars(t *testing.T) {
	const reply = "zero-config-pong"
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText(reply, "stop", nil)))

	home := t.TempDir()
	wfHome := filepath.Join(home, ".wonderful")
	t.Setenv("HOME", home)
	t.Setenv("WF_HOME", wfHome)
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
	if _, err := os.Stat(filepath.Join(wfHome, "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("config.toml must not exist, stat = %v", err)
	}

	wfprovider.ResetModelsForTest()
	defer wfprovider.ResetModelsForTest()

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "s-zero")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := wfrun.Run(ctx, wfcli.HeadlessRequest{Prompt: "hi", SessionID: "s-zero", Sink: w})
	if err != nil {
		t.Fatalf("wfrun.Run = %v", err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	if _, err := w.Result(wfheadless.StopReasonFromExit(resp.Exit), resp.Usage); err != nil {
		t.Fatal(err)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal(out.Bytes(), &rr); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out.String())
	}
	if rr.Text != reply {
		t.Fatalf("text = %q, want %q", rr.Text, reply)
	}
	if p.Hits() != 1 {
		t.Fatalf("provider hits = %d, want 1", p.Hits())
	}
	reqs := p.Requests()
	if auth := reqs[0].Header.Get("Authorization"); !strings.Contains(auth, "test") {
		t.Fatalf("authorization = %q, want key from OPENAI_API_KEY", auth)
	}
}
