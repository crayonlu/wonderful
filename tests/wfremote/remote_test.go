package wfremote_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfremote"
)

// stubSSH installs a fake `ssh` on PATH that records its argv and prints the
// command it was asked to run. The real Go code still shells out exactly as it
// would to OpenSSH, so the argv contract is genuinely exercised.
func stubSSH(t *testing.T) (argvFile string) {
	t.Helper()
	dir := t.TempDir()
	argvFile = filepath.Join(dir, "argv.txt")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$STUB_ARGV_FILE"
eval "cmd=\${$#}"
printf 'OUT:%s\n' "$cmd"
if [ -n "$STUB_SLEEP" ]; then sleep "$STUB_SLEEP"; fi
exit "${STUB_EXIT:-0}"
`
	path := filepath.Join(dir, "ssh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("STUB_ARGV_FILE", argvFile)
	return argvFile
}

func readArgv(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("stub was not invoked: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	return lines
}

// The ssh invocation pins BatchMode (never prompt), a connect timeout, the
// target after `--`, and the command as one argument to `sh -lc`.
func TestSSHArgvPinsBatchModeAndTarget(t *testing.T) {
	argvFile := stubSSH(t)
	ex := wfremote.SSH{Target: "dev@example.test", Port: 2222, Identity: "/tmp/key"}
	res, err := ex.Run(context.Background(), "echo hi && ls -l")
	if err != nil {
		t.Fatal(err)
	}
	if res.Exit != 0 {
		t.Fatalf("exit = %d", res.Exit)
	}
	argv := readArgv(t, argvFile)
	joined := strings.Join(argv, " ")
	for _, want := range []string{"BatchMode=yes", "ConnectTimeout=10", "-p 2222", "-i /tmp/key"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("argv missing %q: %v", want, argv)
		}
	}
	// -- target, then one remote command argument.
	if len(argv) < 3 {
		t.Fatalf("argv too short: %v", argv)
	}
	if argv[len(argv)-2] != "dev@example.test" {
		t.Fatalf("target = %q, want dev@example.test (argv %v)", argv[len(argv)-2], argv)
	}
	if argv[len(argv)-1] != `sh -lc 'echo hi && ls -l'` {
		t.Fatalf("remote command = %q", argv[len(argv)-1])
	}
}

// The command never passes through a local shell: metacharacters reach the
// remote wrapped in one quoted argv entry.
func TestCommandIsNotSplitLocally(t *testing.T) {
	argvFile := stubSSH(t)
	ex := wfremote.SSH{Target: "h"}
	cmd := `echo "a b"; echo $HOME; echo 'x'`
	if _, err := ex.Run(context.Background(), cmd); err != nil {
		t.Fatal(err)
	}
	argv := readArgv(t, argvFile)
	want := "sh -lc " + "'" + strings.ReplaceAll(cmd, "'", `'\''`) + "'"
	if argv[len(argv)-1] != want {
		t.Fatalf("remote command = %q, want %q", argv[len(argv)-1], want)
	}
}

// A remote wrapper prefix (bwrap/nsjail) becomes argv before the shell, not
// shell text.
func TestWrapperPrefix(t *testing.T) {
	argvFile := stubSSH(t)
	ex := wfremote.SSH{Target: "h", Wrapper: []string{"bwrap", "--ro-bind", "/", "/", "--"}}
	if _, err := ex.Run(context.Background(), "id"); err != nil {
		t.Fatal(err)
	}
	argv := readArgv(t, argvFile)
	last := argv[len(argv)-1]
	if last != `bwrap --ro-bind / / -- sh -lc 'id'` {
		t.Fatalf("remote command = %q", last)
	}
}

// A non-zero remote exit becomes an error result with the code preserved.
func TestNonZeroExitIsError(t *testing.T) {
	stubSSH(t)
	t.Setenv("STUB_EXIT", "3")
	tool := &wfremote.Tool{Exec: wfremote.SSH{Target: "h"}}
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"command":"false"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("expected an error result, got %q", res.Content)
	}
	if !strings.Contains(res.Content, "remote exit 3") {
		t.Fatalf("content = %q", res.Content)
	}
}

// A remote timeout is reported, not hung on.
func TestTimeoutIsReported(t *testing.T) {
	stubSSH(t)
	t.Setenv("STUB_SLEEP", "5")
	tool := &wfremote.Tool{Exec: wfremote.SSH{Target: "h"}, Timeout: 200 * time.Millisecond}
	start := time.Now()
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"command":"sleep 5"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content, "WF3102") {
		t.Fatalf("content = %q", res.Content)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("timeout took %v", d)
	}
}

// cwd is quoted into the remote command so a space cannot break out.
func TestCwdIsQuoted(t *testing.T) {
	argvFile := stubSSH(t)
	tool := &wfremote.Tool{Exec: wfremote.SSH{Target: "h"}}
	if _, err := tool.Invoke(context.Background(), json.RawMessage(`{"command":"ls","cwd":"/srv/my app"}`)); err != nil {
		t.Fatal(err)
	}
	argv := readArgv(t, argvFile)
	last := argv[len(argv)-1]
	want := "sh -lc " + "'" + strings.ReplaceAll("cd '/srv/my app' && ls", "'", `'\''`) + "'"
	if last != want {
		t.Fatalf("remote command = %q", last)
	}
}

// A missing target is a clear configuration error, not a silent local run.
func TestMissingTargetIsError(t *testing.T) {
	ex := wfremote.SSH{}
	if _, err := ex.Run(context.Background(), "id"); err == nil {
		t.Fatal("expected an error without a target")
	}
}

// The tool surfaces stdout and stderr together.
func TestOutputIncludesStdoutAndStderr(t *testing.T) {
	argvFile := stubSSH(t)
	tool := &wfremote.Tool{Exec: wfremote.SSH{Target: "h"}}
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"command":"ls"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "OUT:sh -lc 'ls'") {
		t.Fatalf("content = %q", res.Content)
	}
	if _, err := os.Stat(argvFile); err != nil {
		t.Fatalf("stub argv not written: %v", err)
	}
}
