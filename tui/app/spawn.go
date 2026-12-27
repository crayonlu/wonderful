// Package app's on-demand server connection helper (issue 0818): dial an
// existing wf-server socket first, otherwise spawn the wf-server binary
// detached in its own session and wait for its socket + auth-token.
package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// spawnReadyTimeout bounds how long ConnectOrSpawn waits for a freshly spawned
// server to publish its auth-token and accept Unix-socket connections.
const spawnReadyTimeout = 5 * time.Second

// DefaultSocket returns WF_SERVER_SOCKET when set, otherwise the user's
// ~/.wonderful/server/server.sock.
func DefaultSocket() string {
	if s := os.Getenv("WF_SERVER_SOCKET"); s != "" {
		return s
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".wonderful", "server", "server.sock")
}

// ResolveServerBin resolves the wf-server binary to spawn: explicit value,
// WF_SERVER_BIN, a sibling of the running executable, or PATH. It returns ""
// when no binary is available.
func ResolveServerBin(explicit string) string {
	if explicit == "" {
		explicit = os.Getenv("WF_SERVER_BIN")
	}
	if explicit != "" {
		return explicit
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "wf-server")
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath("wf-server"); err == nil {
		return p
	}
	return ""
}

// ConnectOrSpawn returns the socket path and auth token of a live wf-server.
// It dials sock first; if nothing is listening and a wf-server binary is
// resolvable, it spawns `wf-server --socket <sock>` detached in its own session
// and waits up to 5s for both the socket and auth-token. When no binary is
// available it returns an error promptly instead of hanging.
func ConnectOrSpawn(ctx context.Context, sock, serverBin string) (string, string, error) {
	if sock == "" {
		sock = DefaultSocket()
	}
	if sock == "" {
		return "", "", errors.New("WF0001: no server socket configured")
	}
	if dialSocket(ctx, sock) {
		return sock, tokenFromFile(sock), nil
	}
	bin := ResolveServerBin(serverBin)
	if bin == "" {
		return "", "", errors.New("WF0002: wf-server binary not found (start one or set WF_SERVER_BIN/PATH)")
	}
	dir := filepath.Dir(sock)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("WF0003: create server directory: %w", err)
	}
	cmd := exec.Command(bin, "--socket", sock, "--relay-on-demand", "--relay-idle-exit", "5m")
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return "", "", fmt.Errorf("WF0004: spawn wf-server: %w", err)
	}
	go func() { _ = cmd.Wait() }()

	deadline := time.Now().Add(spawnReadyTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	for {
		if tok := tokenFromFile(sock); tok != "" && dialSocket(ctx, sock) {
			return sock, tok, nil
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return "", "", fmt.Errorf("WF0005: wf-server did not become ready on %s", sock)
}

func dialSocket(ctx context.Context, sock string) bool {
	dctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dctx, "unix", sock)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func tokenFromFile(sock string) string {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(sock), "auth-token"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
