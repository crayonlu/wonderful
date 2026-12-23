package wftestkit

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Sandbox is the isolated environment a test binary runs in. Every writable
// path points into a per-test temp dir, so a run cannot touch the real home.
type Sandbox struct {
	Home   string
	Config string
	State  string
	Cache  string
	Tmp    string
	// Work, when set, is the child's working directory. It is also the project
	// root for policy checks (0602), so tests can place .wf/ under it.
	Work string
	Env  map[string]string
}

// NewSandbox creates the isolated directories under the test temp dir.
func NewSandbox(t testing.TB) *Sandbox {
	t.Helper()
	root := t.TempDir()
	s := &Sandbox{
		Home:   root + "/home",
		Config: root + "/config",
		State:  root + "/state",
		Cache:  root + "/cache",
		Tmp:    root + "/tmp",
	}
	for _, d := range []string{s.Home, s.Config, s.State, s.Cache, s.Tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("sandbox mkdir %s: %v", d, err)
		}
	}
	s.Env = map[string]string{
		"HOME":            s.Home,
		"XDG_CONFIG_HOME": s.Config,
		"XDG_STATE_HOME":  s.State,
		"XDG_CACHE_HOME":  s.Cache,
		"TMPDIR":          s.Tmp,
		"TZ":              "UTC",
		"LANG":            "C.UTF-8",
		"LC_ALL":          "C.UTF-8",
	}
	return s
}

// RunResult is the outcome of one binary run.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
	Env      []string
}

// HasEnv reports whether the child environment carried key (prefix match).
func (r *RunResult) HasEnv(key string) bool {
	for _, e := range r.Env {
		if strings.HasPrefix(e, key+"=") {
			return true
		}
	}
	return false
}

// RunBinary executes a real binary with the sandbox environment. The child
// inherits only PATH plus the sandbox variables, so a stray proxy or API key
// in the developer shell cannot leak into a test run.
func RunBinary(ctx context.Context, path string, args []string, sb *Sandbox, extra map[string]string) (*RunResult, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = childEnv(sb, extra)
	if sb != nil && sb.Work != "" {
		cmd.Dir = sb.Work
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	start := time.Now()
	err := cmd.Run()
	res := &RunResult{Stdout: out.String(), Stderr: errb.String(), Duration: time.Since(start), Env: cmd.Env}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
			return res, nil
		}
		return res, err
	}
	return res, nil
}

// RunBinaryPTY executes the binary attached to a pseudo-terminal and returns
// the raw bytes the process wrote. Interactive-only output (alt screen, cursor
// control) is observable only through this path.
func RunBinaryPTY(ctx context.Context, path string, args []string, sb *Sandbox, extra map[string]string) (*RunResult, error) {
	if runtime.GOOS == "windows" {
		return nil, fmt.Errorf("wftestkit: pty harness is unix-only")
	}
	return runPTY(ctx, path, args, sb, extra)
}

// RunBinaryPTYInput is RunBinaryPTY with typed input, for interactive prompts.
func RunBinaryPTYInput(ctx context.Context, path string, args []string, input string, sb *Sandbox, extra map[string]string) (*RunResult, error) {
	if runtime.GOOS == "windows" {
		return nil, fmt.Errorf("wftestkit: pty harness is unix-only")
	}
	return runPTYInput(ctx, path, args, input, sb, extra)
}

func childEnv(sb *Sandbox, extra map[string]string) []string {
	env := []string{"PATH=" + os.Getenv("PATH")}
	if sb != nil {
		for k, v := range sb.Env {
			env = append(env, k+"="+v)
		}
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}
