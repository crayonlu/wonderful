package wftestkit_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
)

var (
	buildOnce sync.Once
	buildPath string
	buildErr  error
)

// binary builds the real wf binary once per test process.
func binary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "wf-e2e-")
		if err != nil {
			buildErr = err
			return
		}
		out := filepath.Join(dir, "wf")
		cmd := exec.Command("go", "build", "-o", out, "../../cmd/wf")
		if b, err := cmd.CombinedOutput(); err != nil {
			buildErr = &buildFailure{err: err, out: string(b)}
			return
		}
		buildPath = out
	})
	if buildErr != nil {
		t.Fatalf("build wf: %v", buildErr)
	}
	return buildPath
}

type buildFailure struct {
	err error
	out string
}

func (b *buildFailure) Error() string { return b.err.Error() + "\n" + b.out }

// AC-0901-5: the harness runs the real binary and asserts its exit code and
// output, with HOME/XDG/TMPDIR redirected into the test sandbox.
func TestBinaryRunsUnderSandbox(t *testing.T) {
	bin := binary(t)
	sb := wftestkit.NewSandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := wftestkit.RunBinary(ctx, bin, []string{"plugins", "list", "--json"}, sb, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	var plugins []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &plugins); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, res.Stdout)
	}
	if len(plugins) == 0 {
		t.Fatal("no plugins listed")
	}
	if !res.HasEnv("HOME") || !res.HasEnv("TZ") || !res.HasEnv("XDG_STATE_HOME") {
		t.Fatalf("sandbox env not applied: %v", res.Env)
	}
	for _, proxy := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		if res.HasEnv(proxy) {
			t.Fatalf("%s leaked into the child environment", proxy)
		}
	}
	entries, err := os.ReadDir(sb.Home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("binary wrote into $HOME: %v", entries)
	}
}

// A bad flag is a typed error on a real process, not just an in-process code.
func TestBinaryReportsTypedError(t *testing.T) {
	bin := binary(t)
	sb := wftestkit.NewSandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := wftestkit.RunBinary(ctx, bin, []string{"run", "--prompt", "hi", "--output-format", "xml"}, sb, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 {
		t.Fatal("unknown output format must fail")
	}
	if !strings.Contains(res.Stderr, "WF8001") {
		t.Fatalf("stderr = %q, want WF8001", res.Stderr)
	}
}

// AC-0901-5 (pty half): the same binary runs under a pseudo-terminal and the
// raw bytes are observable.
func TestBinaryUnderPTY(t *testing.T) {
	bin := binary(t)
	sb := wftestkit.NewSandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := wftestkit.RunBinaryPTY(ctx, bin, []string{"plugins", "list"}, sb, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, out = %q", res.ExitCode, res.Stdout)
	}
	if !strings.Contains(res.Stdout, "tool.registry") {
		t.Fatalf("pty output = %q", res.Stdout)
	}
}
