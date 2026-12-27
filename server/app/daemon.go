package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/crayonlu/wonderful/server/transport"
)

func (s *Server) serverInfo() map[string]any {
	return map[string]any{
		"pid":                   os.Getpid(),
		"serverProtocolVersion": 1,
		"binaryVersion":         s.opts.BinaryVersion,
		"activeRuntimes":        s.reg.ActiveCount(),
		"activeTurnCount":       s.activeTurnCount(),
		"draining":              s.draining.Load(),
	}
}

func (s *Server) activeTurnCount() int {
	n := 0
	for _, id := range s.reg.ResidentIDs() {
		if drv, ok := s.reg.Driver(id); ok && drv != nil {
			st := drv.State()
			if st == "running" || st == "needs_input" {
				n++
			}
		}
	}
	return n
}

// Relaunch validates a strictly newer version and starts draining asynchronously
// so the RPC response is delivered before shutdown (issue 0818).
func (s *Server) Relaunch(toVersion string) error {
	cur := s.opts.BinaryVersion
	if CompareVersion(toVersion, cur) <= 0 {
		return RPCError(-32602, "WF8102", "server.relaunch",
			fmt.Sprintf("target version %s must be strictly newer than %s", toVersion, cur))
	}
	s.draining.Store(true)
	go s.StartDrain(context.Background(), s.opts.DrainTimeout)
	return nil
}

// StartDrain stops new prompts, waits up to timeout for running turns to finish,
// flushes durable logs, broadcasts server_shutting_down and invokes OnShutdown.
func (s *Server) StartDrain(ctx context.Context, timeout time.Duration) map[string]any {
	s.draining.Store(true)
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for s.activeTurnCount() > 0 && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	// Any still-running turns are interrupted and logs flushed before exit.
	if s.activeTurnCount() > 0 {
		for _, id := range s.reg.ResidentIDs() {
			_ = s.CancelSession(id)
			s.flushSession(id)
		}
	}
	s.broadcastAll("_com.wonderful/server/shutting_down", map[string]any{"reason": "update"})
	s.shutOnce.Do(func() {
		close(s.ShutdownDone)
		if s.OnShutdown != nil {
			s.OnShutdown()
		}
	})
	return map[string]any{"ok": true, "drained": true}
}

func (s *Server) flushSession(id string) {
	if drv, ok := s.reg.Driver(id); ok && drv != nil {
		sess := controlSessionOf(drv)
		if sess != nil {
			_ = sess.Flush(context.Background())
		}
	}
}

func (s *Server) broadcastAll(method string, params any) {
	s.mu.Lock()
	conns := make([]*transport.Conn, 0, len(s.clients))
	for _, c := range s.clients {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Notify(method, params)
	}
}

// RunIdleReaper unloads idle resident sessions after IdleTimeout (never active,
// pending or pinned ones). Only acts when IdleTimeout > 0.
func (s *Server) RunIdleReaper(ctx context.Context) {
	if s.opts.IdleTimeout <= 0 {
		return
	}
	tick := time.Duration(200 * time.Millisecond)
	if s.opts.IdleTimeout < tick {
		tick = s.opts.IdleTimeout / 4
		if tick <= 0 {
			tick = time.Millisecond * 20
		}
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.reapIdleOnce(time.Now())
		}
	}
}

func (s *Server) reapIdleOnce(now time.Time) {
	var pinned map[string]bool
	if s.opts.Store != nil {
		if snap, err := s.opts.Store.Snapshot(); err == nil {
			for _, m := range snap.Members {
				if m.Pinned {
					if pinned == nil {
						pinned = map[string]bool{}
					}
					pinned[m.SessionID] = true
				}
			}
		}
	}
	for _, id := range s.reg.ResidentIDs() {
		if pinned[id] {
			continue
		}
		act := s.sessionActivity(id)
		if act != "idle" && act != "completed" && act != "failed" {
			continue
		}
		drv, ok := s.reg.Driver(id)
		if !ok || drv == nil || drv.State() != "idle" {
			continue
		}
		// Only unload sessions that have been idle for at least IdleTimeout.
		age := now.Sub(time.UnixMilli(s.lastTouchOf(id)))
		if age >= s.opts.IdleTimeout {
			_ = s.reg.Close(context.Background(), id)
		}
	}
	s.recomputeRoster()
}

func (s *Server) lastTouchOf(id string) int64 {
	s.reg.mu.Lock()
	defer s.reg.mu.Unlock()
	if e, ok := s.reg.entries[id]; ok {
		if ts := e.lastTouch.Load(); ts > 0 {
			return ts
		}
		return e.createdAt
	}
	return time.Now().UnixMilli()
}

// CompareVersion compares numeric dotted versions (v prefix optional).
// Returns -1 if a < b, 0 if equal, +1 if a > b.
func CompareVersion(a, b string) int {
	na := versionNums(a)
	nb := versionNums(b)
	for i := 0; i < len(na) || i < len(nb); i++ {
		va, vb := 0, 0
		if i < len(na) {
			va = na[i]
		}
		if i < len(nb) {
			vb = nb[i]
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return 0
}

func versionNums(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			n = 0
		}
		out = append(out, n)
	}
	return out
}

// ShouldReclaimZombie enforces Grok's safe reclaim rule: never reclaim an
// externally-supervised server; only a --relay-on-demand leader unresponsive
// for >= 30s and strictly older than the requesting client.
func ShouldReclaimZombie(relayOnDemand bool, unresponsiveFor time.Duration, serverVersion, clientVersion string) bool {
	if !relayOnDemand {
		return false
	}
	if unresponsiveFor < 30*time.Second {
		return false
	}
	return CompareVersion(serverVersion, clientVersion) < 0
}

// SpawnOptions configures ConnectOrSpawn.
type SpawnOptions struct {
	SocketPath string
	BinaryPath string
	Token      string
	Args       []string // extra server CLI args (e.g. --relay-on-demand)
	LogPath    string
	Timeout    time.Duration
}

// ConnectOrSpawn connects to an existing server or spawns a detached wf-server
// process and waits for its initialize handshake (issue 0818).
func ConnectOrSpawn(ctx context.Context, opts SpawnOptions) (*transport.Conn, error) {
	_, sock, _ := transport.DefaultPaths(opts.SocketPath)
	dir := filepath.Dir(sock)
	token := opts.Token
	if token == "" {
		if t, err := transport.ReadToken(dir); err == nil {
			token = t
		}
	}
	// Fast path: already running and token known.
	if token != "" {
		dctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		c, err := transport.Dial(dctx, sock, token, nil)
		cancel()
		if err == nil {
			return c, nil
		}
	}
	bin := opts.BinaryPath
	if bin == "" {
		if exe, err := os.Executable(); err == nil {
			cand := filepath.Join(filepath.Dir(exe), "wf-server")
			if _, err := os.Stat(cand); err == nil {
				bin = cand
			}
		}
		if bin == "" {
			if b, err := exec.LookPath("wf-server"); err == nil {
				bin = b
			}
		}
	}
	if bin == "" {
		return nil, errors.New("wf-server binary not found; pass BinaryPath or install wf-server on PATH")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	logPath := opts.LogPath
	if logPath == "" {
		logPath = filepath.Join(dir, "server.log")
	}
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer lf.Close()

	args := append([]string{"--socket", sock}, opts.Args...)
	cmd := exec.Command(bin, args...)
	cmd.Stdin = nil
	cmd.Stdout = lf
	cmd.Stderr = lf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Do not Wait in this process on happy path: server detaches via Setsid.
	go func() { _ = cmd.Wait() }()

	to := opts.Timeout
	if to <= 0 {
		to = 10 * time.Second
	}
	deadline := time.Now().Add(to)
	for time.Now().Before(deadline) {
		if token == "" {
			if t, err := transport.ReadToken(dir); err == nil {
				token = t
			}
		}
		if token != "" {
			dctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			c, err := transport.Dial(dctx, sock, token, nil)
			cancel()
			if err == nil {
				return c, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("server did not become ready within %v: %s", to, tailFile(logPath, 4096))
}

func tailFile(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	start := int64(0)
	if fi.Size() > int64(n) {
		start = fi.Size() - int64(n)
	}
	buf := make([]byte, fi.Size()-start)
	_, err = f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	return string(buf)
}
