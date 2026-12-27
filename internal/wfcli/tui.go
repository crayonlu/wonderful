// Package wfcli's `wf tui` bridge is a thin os/exec launcher for wf-tui.
// It must never import server/ or any UI package (issue 0838 / ADR 0007).
package wfcli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// findTuiBinary resolves wf-tui from WF_TUI_BIN, the sibling directory
// of the running wf executable, or PATH, in that order.
func findTuiBinary() (string, error) {
	if explicit := os.Getenv("WF_TUI_BIN"); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && !info.IsDir() {
			return explicit, nil
		}
		return "", fmt.Errorf("WF_TUI_BIN %q not found", explicit)
	}
	if exe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exe), "wf-tui")
		if info, err := os.Stat(sibling); err == nil && !info.IsDir() {
			return sibling, nil
		}
	}
	return exec.LookPath("wf-tui")
}

// runTui forwards all arguments, stdio and the exit code to wf-tui.
func runTui(args []string, stdout, stderr io.Writer) int {
	bin, err := findTuiBinary()
	if err != nil {
		fmt.Fprintln(stderr, "wf tui:", err)
		return 127
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdin = Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		fmt.Fprintln(stderr, "wf tui:", err)
		return 127
	}
	return 0
}
