package wfmcp

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// DefaultOAuthHooks are the interactive hooks used by the plugin: open the
// consent page in the platform browser, and accept a pasted code on a terminal.
// A headless run has neither, and the flow fails with WF6605 telling the user to
// authorize first.
func DefaultOAuthHooks() OAuthHooks {
	return OAuthHooks{OpenURL: openBrowser, ReadCode: readCodeFromStdin}
}

// openBrowser is best effort: a failure is not fatal because ReadCode can still
// finish the flow.
func openBrowser(url string) error {
	var cmd []string
	switch runtime.GOOS {
	case "darwin":
		cmd = []string{"open", url}
	case "windows":
		cmd = []string{"rundll32", "url.dll,FileProtocolHandler", url}
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return fmt.Errorf("no display")
		}
		cmd = []string{"xdg-open", url}
	}
	return exec.Command(cmd[0], cmd[1:]...).Start()
}

// readCodeFromStdin prints the URL and reads the pasted code. It refuses when
// stdin is not a terminal, so a pipe never blocks a headless run.
func readCodeFromStdin(_ context.Context, url string) (string, error) {
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return "", fmt.Errorf("no terminal to read the authorization code")
	}
	fmt.Fprintf(os.Stderr, "\nAuthorize wonderful in your browser:\n\n  %s\n\nPaste the code (or the full redirect URL): ", url)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSpace(line)
	// Accept either the bare code or the full callback URL.
	if i := strings.Index(line, "code="); i >= 0 {
		line = line[i+len("code="):]
		if j := strings.IndexAny(line, "& \t"); j >= 0 {
			line = line[:j]
		}
	}
	if line == "" {
		return "", fmt.Errorf("empty authorization code")
	}
	return line, nil
}
