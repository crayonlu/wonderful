package wfrun_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// approvalConfig enables approval.policy on top of the headless preset.
func approvalConfig(t *testing.T, baseURL, approval string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wf.toml")
	body := `[plugins]
preset = "headless"
enable = ["approval.policy"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
model = "fake/model"
base_url = "` + baseURL + `"
api_key_env = "WF_FAKE_KEY"
` + approval
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runApprovalBinary(t *testing.T, args []string, sb *wftestkit.Sandbox, extra map[string]string) *wftestkit.RunResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), args, sb, extra)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// AC-03: headless without an allowlist denies the write and the model sees
// WF6002; the file is never created.
func TestE2ENoTtyDeniesWithoutAllowlist(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "denied.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"x"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sb := wftestkit.NewSandbox(t)
	t.Setenv("WF_APPROVAL_TTY", "0")
	res := runApprovalBinary(t, []string{
		"run", "--prompt", "write it", "--output-format", "json", "--session-id", "ap-deny",
	}, sb, map[string]string{
		"WF_CONFIG":       approvalConfig(t, p.BaseURL(), "[approval]\nmode = \"ask\"\n"),
		"WF_SESSION_DIR":  filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":     "test-key",
		"WF_WORKSPACE":    dir,
		"WF_APPROVAL_TTY": "0",
	})
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("file was written without approval: %v", err)
	}
	var sawDenial bool
	for _, body := range p.Bodies() {
		if strings.Contains(body, "WF6002") {
			sawDenial = true
		}
	}
	if !sawDenial {
		t.Fatalf("no WF6002 in the follow-up request: %v", p.Bodies())
	}
}

// AC-03: an allowlisted path executes without a human.
func TestE2ENoTtyAllowlistExecutes(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "allowed.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"ok"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sb := wftestkit.NewSandbox(t)
	res := runApprovalBinary(t, []string{
		"run", "--prompt", "write it", "--output-format", "json", "--session-id", "ap-allow",
	}, sb, map[string]string{
		"WF_CONFIG": approvalConfig(t, p.BaseURL(),
			"[approval]\nmode = \"ask\"\n[approval.allow]\npaths = [\""+dir+"/**\"]\n"),
		"WF_SESSION_DIR":  filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":     "test-key",
		"WF_WORKSPACE":    dir,
		"WF_APPROVAL_TTY": "0",
	})
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("allowlisted write missing: %v", err)
	}
	if string(b) != "ok" {
		t.Fatalf("content = %q", b)
	}
}

// AC-02: on a tty, a yes answer lets the write run.
func TestE2ETtyYesExecutes(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "tty.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"ok"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sb := wftestkit.NewSandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinaryPTYInput(ctx, wfBinary(t), []string{
		"run", "--prompt", "write it", "--output-format", "json", "--session-id", "ap-tty",
	}, "y\n", sb, map[string]string{
		"WF_CONFIG":      approvalConfig(t, p.BaseURL(), "[approval]\nmode = \"ask\"\n"),
		"WF_SESSION_DIR": filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":    "test-key",
		"WF_WORKSPACE":   dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, output = %s", res.ExitCode, res.Stdout)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("tty yes did not write: %v; output=%s", err, res.Stdout)
	}
}
