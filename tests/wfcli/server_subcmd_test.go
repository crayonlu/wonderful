package wfcli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
)

// TestWFServerSubcommandForwardsArgsAndExitCode verifies that `wf server` is a
// thin launcher: flags, stdio and the child exit code pass straight through
// without the CLI importing server/ or any UI package (0833 / ADR 0007).
func TestWFServerSubcommandForwardsArgsAndExitCode(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "trace.txt")
	bin := filepath.Join(dir, "fake-wf-server")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" >> " + trace + "\n" +
		"cat >> " + trace + "\n" +
		"echo server-out\n" +
		"echo server-err >&2\n" +
		"exit 7\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_SERVER_BIN", bin)

	oldStdin := wfcli.Stdin
	wfcli.Stdin = strings.NewReader("stdin-payload\n")
	defer func() { wfcli.Stdin = oldStdin }()

	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"server", "--socket", "/tmp/s.sock", "serve"}, &out, &errb)
	if code != 7 {
		t.Fatalf("exit code = %d, want 7 (stderr=%q)", code, errb.String())
	}
	if out.String() != "server-out\n" || errb.String() != "server-err\n" {
		t.Fatalf("stdio not forwarded: stdout=%q stderr=%q", out.String(), errb.String())
	}
	got, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	want := "--socket\n/tmp/s.sock\nserve\nstdin-payload\n"
	if string(got) != want {
		t.Fatalf("forwarded args+stdin = %q, want %q", string(got), want)
	}

	var usageOut bytes.Buffer
	if rc := wfcli.Run([]string{"help"}, &usageOut, &bytes.Buffer{}); rc != 0 {
		t.Fatalf("help returned %d", rc)
	}
	if !strings.Contains(usageOut.String(), "wf server [wf-server flags...]") {
		t.Fatalf("usage missing wf server: %q", usageOut.String())
	}
}
