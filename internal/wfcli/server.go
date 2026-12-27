// Package wfcli's `wf server` bridge is a thin os/exec launcher for wf-server.
// It must never import server/ or any UI package (issue 0833 / ADR 0007).
package wfcli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// findServerBinary resolves wf-server from WF_SERVER_BIN, the sibling directory
// of the running wf executable, or PATH, in that order.
func findServerBinary() (string, error) {
	if explicit := os.Getenv("WF_SERVER_BIN"); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && !info.IsDir() {
			return explicit, nil
		}
		return "", fmt.Errorf("WF_SERVER_BIN %q not found", explicit)
	}
	if exe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exe), "wf-server")
		if info, err := os.Stat(sibling); err == nil && !info.IsDir() {
			return sibling, nil
		}
	}
	return exec.LookPath("wf-server")
}

// runServer forwards all arguments, stdio and the exit code to wf-server.
func runServer(args []string, stdout, stderr io.Writer) int {
	bin, err := findServerBinary()
	if err != nil {
		fmt.Fprintln(stderr, "wf server:", err)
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
		fmt.Fprintln(stderr, "wf server:", err)
		return 127
	}
	return 0
}
