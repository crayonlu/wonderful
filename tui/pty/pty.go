// Package pty starts the wf-tui binary on a real pseudo-terminal and exposes
// its virtual screen for assertions (issue 0831).
package pty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/crayonlu/wonderful/tui/screengrid"
)

// Session is one live PTY-attached TUI process.
type Session interface {
	Send(data string) error
	Resize(cols, rows int) error
	Grid() [][]rune
	Screen() string
	WaitFor(substr string, timeout time.Duration) error
	WaitExit(timeout time.Duration) error
	Close() error
}

type session struct {
	t    testing.TB
	cmd  *exec.Cmd
	f    *os.File
	grid *screengrid.Grid
	done chan struct{}
	once sync.Once
	mu   sync.Mutex
}

// StartTuiPTY launches binPath on a PTY of the given size and feeds its output
// into a screen grid. The process group is killed on test cleanup.
func StartTuiPTY(t testing.TB, binPath string, args []string, env map[string]string, cols, rows int) Session {
	t.Helper()
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	cmd := exec.Command(binPath, args...)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	// pty.StartWithSize sets Setsid/Setctty itself; adding Setpgid on top makes
	// macOS fail the fork/exec with EPERM.
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		t.Fatalf("start %s on pty: %v", binPath, err)
	}
	s := &session{t: t, cmd: cmd, f: f, grid: screengrid.New(cols, rows), done: make(chan struct{})}
	go func() {
		_, _ = f.WriteTo(s.grid)
		close(s.done)
	}()
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// Send writes raw bytes (keystrokes) to the PTY.
func (s *session) Send(data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.f.Write([]byte(data))
	return err
}

// Resize changes the PTY window size and resets the virtual grid.
func (s *session) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := pty.Setsize(s.f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		return err
	}
	s.grid.Resize(cols, rows)
	return nil
}

// Grid returns the current virtual screen matrix.
func (s *session) Grid() [][]rune { return s.grid.Grid() }

// Screen returns the current virtual screen text.
func (s *session) Screen() string { return s.grid.Text() }

// WaitFor polls the screen until substr appears (or the timeout expires).
func (s *session) WaitFor(substr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if s.grid.Contains(substr) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for %q on screen:\n%s", substr, s.grid.Text())
		}
		select {
		case <-s.done:
			// Process closed: one last check then report.
			if s.grid.Contains(substr) {
				return nil
			}
			return fmt.Errorf("process exited before %q appeared:\n%s", substr, s.grid.Text())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// WaitExit waits for the process to exit successfully.
func (s *session) WaitExit(timeout time.Duration) error {
	select {
	case <-s.done:
	case <-time.After(timeout):
		return errors.New("tui process did not exit in time")
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- s.cmd.Wait() }()
	select {
	case err := <-waitDone:
		return err
	case <-time.After(timeout):
		return errors.New("tui process did not reap in time")
	}
}

// Close kills the process group and releases the PTY (idempotent).
func (s *session) Close() error {
	s.once.Do(func() {
		if s.cmd.Process != nil {
			_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = s.f.Close()
	})
	return nil
}
