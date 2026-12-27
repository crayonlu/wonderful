package wfcli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
)

// TestWFTuiSubcommandForwardsArgsAndExitCode verifies that `wf tui` is a thin
// launcher: flags, stdio and the child exit code pass straight through without
// the CLI importing tui/ or any UI package (0838 AC-4 / ADR 0007).
func TestWFTuiSubcommandForwardsArgsAndExitCode(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "trace.txt")
	bin := filepath.Join(dir, "fake-wf-tui")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" >> " + trace + "\n" +
		"cat >> " + trace + "\n" +
		"echo tui-out\n" +
		"echo tui-err >&2\n" +
		"exit 9\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_TUI_BIN", bin)

	oldStdin := wfcli.Stdin
	wfcli.Stdin = strings.NewReader("stdin-payload\n")
	defer func() { wfcli.Stdin = oldStdin }()

	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"tui", "--session", "s-1", "attach"}, &out, &errb)
	if code != 9 {
		t.Fatalf("exit code = %d, want 9 (stderr=%q)", code, errb.String())
	}
	if out.String() != "tui-out\n" || errb.String() != "tui-err\n" {
		t.Fatalf("stdio not forwarded: stdout=%q stderr=%q", out.String(), errb.String())
	}
	got, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	want := "--session\ns-1\nattach\nstdin-payload\n"
	if string(got) != want {
		t.Fatalf("forwarded args+stdin = %q, want %q", string(got), want)
	}

	var helpOut bytes.Buffer
	if rc := wfcli.Run([]string{"--help"}, &helpOut, &bytes.Buffer{}); rc != 0 {
		t.Fatalf("--help returned %d", rc)
	}
	help := helpOut.String()
	if strings.Contains(help, "pre-development stub") {
		t.Fatalf("--help still contains stub banner: %q", help)
	}
	if !strings.Contains(help, "wf — wonderful agent harness") {
		t.Fatalf("--help missing official banner: %q", help)
	}
	if !strings.Contains(help, "wf tui [wf-tui flags...]") {
		t.Fatalf("--help missing wf tui: %q", help)
	}
}
