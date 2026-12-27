package wfcli_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// TestInstalledThreeBinariesColdStartSmoke installs the three real binaries
// into a clean prefix and proves a zero-config end-to-end turn through the
// installed wf binary with only OpenAI env vars set.
func TestInstalledThreeBinariesColdStartSmoke(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "scripts", "install.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("install script: %v", err)
	}
	prefix := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", script, "--prefix", prefix)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install.sh --prefix %s: %v\n%s", prefix, err, out)
	}

	bin := filepath.Join(prefix, "bin")
	names := []string{"wf", "wf-server", "wf-tui"}
	for _, name := range names {
		st, err := os.Stat(filepath.Join(bin, name))
		if err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
		if st.Mode().Perm()&0o111 == 0 {
			t.Fatalf("%s is not executable (mode %04o)", name, st.Mode().Perm())
		}
	}
	ver, err := exec.CommandContext(ctx, filepath.Join(bin, "wf"), "version").CombinedOutput()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(ver)), "wf ") {
		t.Fatalf("wf version = %q err=%v", ver, err)
	}

	// The headless wf binary must stay free of UI dependencies.
	mods, err := exec.CommandContext(ctx, "go", "version", "-m", filepath.Join(bin, "wf")).CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m wf: %v\n%s", err, mods)
	}
	for _, forbidden := range []string{"bubbletea", "lipgloss", "wonderful/tui"} {
		if strings.Contains(strings.ToLower(string(mods)), forbidden) {
			t.Fatalf("wf binary contains UI dependency %q:\n%s", forbidden, mods)
		}
	}

	const reply = "installed-hello"
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText(reply, "stop", nil)))
	sb := wftestkit.NewSandbox(t)
	if _, err := os.Stat(filepath.Join(sb.Home, ".wonderful", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("config.toml must not exist in sandbox, stat = %v", err)
	}
	extra := map[string]string{
		"OPENAI_API_KEY":         "test",
		"OPENAI_BASE_URL":        p.BaseURL(),
		"WF_SESSION_DIR":         filepath.Join(sb.Tmp, "sessions"),
		"WF_CREDENTIALS_PATH":    filepath.Join(sb.Config, "credentials.toml"),
		"WF_USAGE_LEDGER":        filepath.Join(sb.State, "usage.sqlite"),
		"WF_ASK_HEADLESS_POLICY": "no_response",
		"WF_WORKSPACE":           sb.Tmp,
	}
	res, err := wftestkit.RunBinary(ctx, filepath.Join(bin, "wf"),
		[]string{"run", "--prompt", "hello", "--output-format", "json"}, sb, extra)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("wf run exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal([]byte(res.Stdout), &rr); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, res.Stdout)
	}
	if rr.Text != reply {
		t.Fatalf("reply = %q, want %q", rr.Text, reply)
	}
	if p.Hits() != 1 {
		t.Fatalf("provider hits = %d, want 1", p.Hits())
	}
}
