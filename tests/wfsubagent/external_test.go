package wfsubagent_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// fakeCLIs writes executable scripts named claude, codex and grok that echo a
// vendor-specific marker and the prompt argument they received.
func fakeCLIs(t *testing.T) func(string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	markers := map[string]string{
		"claude": "CLAUDE_MARK",
		"codex":  "CODEX_MARK",
		"grok":   "GROK_MARK",
	}
	for name, mark := range markers {
		path := filepath.Join(dir, name)
		script := "#!/bin/sh\n" +
			"last=''\n" +
			"for a in \"$@\"; do last=\"$a\"; done\n" +
			"printf '" + mark + " ARGS:%s PROMPT:%s\\n' \"$*\" \"$last\"\n"
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return func(name string) (string, error) {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}
}

// AC: each external tool gets the vendor's non-interactive flags.
func TestExternalRunnerBuildsVendorCommands(t *testing.T) {
	lookup := fakeCLIs(t)
	r := &wfsubagent.ExternalRunner{Lookup: lookup}
	cases := []struct {
		tool string
		want []string
	}{
		{wfsubagent.ExternalClaude, []string{"-p", "hello", "--output-format", "text"}},
		{wfsubagent.ExternalCodex, []string{"exec", "--skip-git-repo-check", "hello"}},
		{wfsubagent.ExternalGrok, []string{"-p", "hello", "--output-format", "plain"}},
	}
	for _, c := range cases {
		path, args, err := r.BuildCommand(c.tool, "hello")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(args, "|") != strings.Join(c.want, "|") {
			t.Fatalf("%s args = %v, want %v", c.tool, args, c.want)
		}
		if filepath.Base(path) != c.tool {
			t.Fatalf("%s resolved to %s", c.tool, path)
		}
	}
}

// AC: heterogeneous subagents run concurrently inside one Runtime.
func TestExternalRunnerThroughRuntime(t *testing.T) {
	lookup := fakeCLIs(t)
	rt := wfsubagent.New(wfsubagent.Options{
		Runner: &wfsubagent.MultiRunner{External: &wfsubagent.ExternalRunner{Lookup: lookup}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ids := map[string]string{}
	for _, tool := range []string{wfsubagent.ExternalClaude, wfsubagent.ExternalCodex, wfsubagent.ExternalGrok} {
		id, err := rt.Spawn(ctx, wfsubagent.SpawnReq{
			Prompt: "ping", External: tool, Backend: wfsubagent.BackendSDK,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[tool] = id
	}
	var list []string
	for _, id := range ids {
		list = append(list, id)
	}
	results, err := rt.Wait(ctx, list...)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		wfsubagent.ExternalClaude: "CLAUDE_MARK",
		wfsubagent.ExternalCodex:  "CODEX_MARK",
		wfsubagent.ExternalGrok:   "GROK_MARK",
	}
	for tool := range ids {
		found := false
		for _, res := range results {
			if strings.Contains(res.Output, want[tool]) && strings.Contains(res.Output, "ping") {
				found = true
				if res.StopReason != wfsubagent.StopCompleted {
					t.Fatalf("%s stop = %s", tool, res.StopReason)
				}
			}
		}
		if !found {
			t.Fatalf("no result for %s: %+v", tool, results)
		}
	}
}

func TestExternalRunnerMissingBinaryIsWF5107(t *testing.T) {
	r := &wfsubagent.ExternalRunner{Lookup: func(string) (string, error) { return "", errors.New("not found") }}
	_, err := r.Run(context.Background(), wfsubagent.SpawnReq{External: wfsubagent.ExternalClaude, Prompt: "x"})
	if wfcore.CodeOf(err) != wfcore.WF5107 {
		t.Fatalf("error = %v, want WF5107", err)
	}
}

// A timeout kills the agent process group and returns promptly.
func TestExternalRunnerTimeoutKillsTree(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "sleepy")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 30 &\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &wfsubagent.ExternalRunner{Lookup: func(string) (string, error) { return script, nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Run(ctx, wfsubagent.SpawnReq{External: wfsubagent.ExternalGrok, Prompt: "x"})
	if time.Since(start) > 5*time.Second {
		t.Fatalf("timeout did not kill the process group promptly: %v", time.Since(start))
	}
	if err == nil {
		t.Fatal("expected an aborted/timeout error")
	}
}

// AC-8.5 live proof with a real third-party agent: Grok Build spawned as a
// subagent through the Runtime. Runs when WF_LIVE_SUBAGENT=1 and grok exists.
func TestLiveGrokBuildAsSubagent(t *testing.T) {
	if os.Getenv("WF_LIVE_SUBAGENT") != "1" {
		t.Skip("set WF_LIVE_SUBAGENT=1 to run the live Grok Build subagent")
	}
	grokPath, err := lookGrok()
	if err != nil {
		t.Skipf("grok binary not found: %v", err)
	}
	rt := wfsubagent.New(wfsubagent.Options{
		Runner: &wfsubagent.MultiRunner{External: &wfsubagent.ExternalRunner{
			Lookup: func(name string) (string, error) {
				if name == wfsubagent.ExternalGrok {
					return grokPath, nil
				}
				return "", errors.New("only grok configured for live test")
			},
		}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id, err := rt.Spawn(ctx, wfsubagent.SpawnReq{
		External: wfsubagent.ExternalGrok, Backend: wfsubagent.BackendSDK,
		Prompt:  "Reply with exactly: WONDERFUL_SUBAGENT_OK",
		Timeout: 80 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	results, err := rt.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].StopReason != wfsubagent.StopCompleted {
		t.Fatalf("result = %+v", results)
	}
	if !strings.Contains(results[0].Output, "WONDERFUL_SUBAGENT_OK") {
		t.Fatalf("unexpected grok output: %q", results[0].Output)
	}
}

func lookGrok() (string, error) {
	candidates := []string{
		filepath.Join(os.Getenv("HOME"), ".grok", "bin", "grok"),
		"grok",
	}
	for _, c := range candidates {
		if c == "grok" {
			if p, err := exec.LookPath("grok"); err == nil {
				return p, nil
			}
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", errors.New("grok not installed")
}
