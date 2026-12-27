// Package transport provides Unix-socket IPC for the C/S server with flock
// single-instance ownership, 0700/0600 permissions and peer-UID + token auth
// (issue 0811).
package transport

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/server/proto"
	"golang.org/x/sys/unix"
)

const (
	DirMode  = 0o700
	FileMode = 0o600
)

var ErrAlreadyRunning = errors.New("wf.server.v1: another server instance holds the lock")

// ServerInfo is persisted in server.json and returned in initialize.
type ServerInfo struct {
	PID                   int    `json:"pid"`
	SocketPath            string `json:"socket_path"`
	ServerProtocolVersion int    `json:"server_protocol_version"`
	BinaryVersion         string `json:"binary_version"`
	StartedAt             string `json:"started_at,omitempty"`
}

// DefaultPaths resolves the server socket and lock paths.
func DefaultPaths(socketOverride string) (dir, sock, lock string) {
	if socketOverride == "" {
		socketOverride = os.Getenv("WF_SERVER_SOCKET")
	}
	if socketOverride == "" {
		home, _ := os.UserHomeDir()
		base := os.Getenv("WF_HOME")
		if base == "" {
			base = filepath.Join(home, ".wonderful")
		}
		dir = filepath.Join(base, "server")
		sock = filepath.Join(dir, "server.sock")
	} else {
		sock = socketOverride
		dir = filepath.Dir(sock)
	}
	lock = filepath.Join(dir, "server.lock")
	return dir, sock, lock
}

// LockDir acquires an exclusive non-blocking flock on dir/server.lock without
// touching any socket file. Callers must close the returned file to release it.
func LockDir(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, DirMode); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, DirMode); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "server.lock"), os.O_CREATE|os.O_RDWR, FileMode)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(filepath.Join(dir, "server.lock"), FileMode)
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, ErrAlreadyRunning
	}
	return f, nil
}

// Listener wraps the bound Unix socket and holds its flock until Close.
type Listener struct {
	dir      string
	sock     string
	lockFile *os.File
	ln       net.Listener
	Token    string
	Info     ServerInfo

	mu     sync.Mutex
	closed bool
}

// Listen performs: MkdirAll(0700) -> flock -> clean stale socket -> Listen ->
// Chmod(0600) -> write auth-token(0600) and server.json(0600). It never touches
// an existing socket path when flock acquisition fails.
func Listen(socketPath, binaryVersion, authToken string) (*Listener, error) {
	dir, sock, _ := DefaultPaths(socketPath)
	flockFile, err := LockDir(dir)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*Listener, error) {
		_ = flockFile.Close()
		return nil, e
	}
	// Clean stale socket only while holding the exclusive lock AND only if it
	// is not currently serving connections.
	if fi, err := os.Lstat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 {
		if c, derr := net.DialTimeout("unix", sock, 150*time.Millisecond); derr == nil {
			_ = c.Close()
			return fail(fmt.Errorf("socket %s is already serving connections", sock))
		}
		if err := os.Remove(sock); err != nil {
			return fail(err)
		}
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fail(err)
	}
	if err := os.Chmod(sock, FileMode); err != nil {
		_ = ln.Close()
		return fail(err)
	}
	if authToken == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			_ = ln.Close()
			return fail(err)
		}
		authToken = hex.EncodeToString(b)
	}
	tokenPath := filepath.Join(dir, "auth-token")
	if err := os.WriteFile(tokenPath, []byte(authToken+"\n"), FileMode); err != nil {
		_ = ln.Close()
		return fail(err)
	}
	_ = os.Chmod(tokenPath, FileMode)
	info := ServerInfo{
		PID: os.Getpid(), SocketPath: sock,
		ServerProtocolVersion: proto.ServerProtocolVer, BinaryVersion: binaryVersion,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if b, err := json.Marshal(info); err == nil {
		p := filepath.Join(dir, "server.json")
		if err := os.WriteFile(p, b, FileMode); err == nil {
			_ = os.Chmod(p, FileMode)
		}
	}
	return &Listener{dir: dir, sock: sock, lockFile: flockFile, ln: ln, Token: authToken, Info: info}, nil
}

func (l *Listener) Addr() string       { return l.sock }
func (l *Listener) TokenValue() string { return l.Token }

// Accept blocks for the next Unix connection.
func (l *Listener) Accept() (net.Conn, error) { return l.ln.Accept() }

// Close releases the socket and flock. It removes only socket files it owns.
func (l *Listener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	err := l.ln.Close()
	_ = os.Remove(l.sock)
	_ = os.Remove(filepath.Join(l.dir, "server.json"))
	if l.lockFile != nil {
		_ = unix.Flock(int(l.lockFile.Fd()), unix.LOCK_UN)
		_ = l.lockFile.Close()
	}
	return err
}

// ReadToken reads the token file written by Listen.
func ReadToken(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "auth-token"))
	if err != nil {
		return "", err
	}
	return string(bytesTrim(string(b))), nil
}

func bytesTrim(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}
