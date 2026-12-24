package wfrun_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// sandboxConfig enables sandbox.default on the headless preset.
func sandboxConfig(t *testing.T, baseURL, sandbox string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wf.toml")
	body := `[plugins]
preset = "headless"
enable = ["sandbox.default"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
model = "fake/model"
base_url = "` + baseURL + `"
api_key_env = "WF_FAKE_KEY"
` + sandbox
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// AC-01: `wf run` with sandbox.default refuses an outside write, while an
// inside write still works.
func TestE2ERunShellSandboxed(t *testing.T) {
	ws := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "escaped.txt")
	inside := filepath.Join(ws, "kept.txt")

	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "run_shell",
			`{"command":"echo escape > '`+outside+`'"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "run_shell",
			`{"command":"echo keep > '`+inside+`'"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sb := wftestkit.NewSandbox(t)
	res := runApprovalBinary(t, []string{
		"run", "--prompt", "run the commands", "--output-format", "json", "--session-id", "sbx-1",
	}, sb, map[string]string{
		"WF_CONFIG":      sandboxConfig(t, p.BaseURL(), "[sandbox]\nprofile = \"workspace\"\n[sandbox.net]\nallow = []\ndeny_all_else = true\n"),
		"WF_SESSION_DIR": filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":    "test-key",
		"WF_WORKSPACE":   ws,
	})
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatalf("sandboxed run_shell escaped the workspace: %s exists", outside)
	}
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("sandboxed run_shell could not write inside the workspace: %v", err)
	}
}
