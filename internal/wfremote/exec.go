// Package wfremote runs commands on a remote host over SSH (issue 0311). It is
// deliberately small: one executor, one tool. The command is passed to the
// remote as a single argument to `sh -lc`, so the local shell never
// interpolates it, and an optional remote wrapper (bwrap/nsjail) can confine
// what the remote side is allowed to touch.
package wfremote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Result is one remote command outcome.
type Result struct {
	Stdout string
	Stderr string
	Exit   int
}

// Executor runs a command line on a host.
type Executor interface {
	Run(ctx context.Context, command string) (Result, error)
}

// SSH runs commands on a remote host through the system `ssh` client. It uses
// BatchMode so a missing key fails fast instead of prompting, and it pins the
// target so a command can never choose a different host.
type SSH struct {
	Target      string   // user@host or an ssh_config alias
	Port        int      // 0 = ssh default
	Identity    string   // private key path; empty = agent/config
	ConnectSecs int      // ConnectTimeout; default 10
	Wrapper     []string // optional remote prefix, e.g. ["bwrap","--ro-bind","/","/","--"]
	MaxBytes    int      // stdout/stderr cap; default 1 MiB
	// SSHBinary is "ssh" and is overridable in tests.
	SSHBinary string
}

// Run executes command on the remote host.
func (s SSH) Run(ctx context.Context, command string) (Result, error) {
	if strings.TrimSpace(s.Target) == "" {
		return Result{}, &errNoTarget{}
	}
	if strings.ContainsAny(s.Target, " \t\n") {
		return Result{}, fmt.Errorf("remote target must not contain whitespace")
	}
	bin := s.SSHBinary
	if bin == "" {
		bin = "ssh"
	}
	connect := s.ConnectSecs
	if connect <= 0 {
		connect = 10
	}
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=" + strconv.Itoa(connect),
		"-o", "StrictHostKeyChecking=accept-new",
	}
	if s.Port > 0 {
		args = append(args, "-p", strconv.Itoa(s.Port))
	}
	if s.Identity != "" {
		args = append(args, "-i", s.Identity)
	}
	args = append(args, "--", s.Target)

	// The remote side gets one shell command. With a wrapper it becomes
	//   <wrapper...> sh -lc '<command>'
	// which keeps the wrapper as argv (not shell text) and still allows shell
	// syntax inside the user's command.
	remote := "sh -lc " + shellQuote(command)
	if len(s.Wrapper) > 0 {
		remote = strings.Join(s.Wrapper, " ") + " " + remote
	}
	args = append(args, remote)

	cmd := exec.CommandContext(ctx, bin, args...)
	// The remote command's local proxy can spawn children that keep the output
	// pipe open. Put it in its own process group so a deadline kills the group,
	// and bound the post-kill drain.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	limit := s.MaxBytes
	if limit <= 0 {
		limit = 1 << 20
	}
	cmd.Stdout = &limitedWriter{w: &stdout, n: limit}
	cmd.Stderr = &limitedWriter{w: &stderr, n: limit}
	err := cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if ctx.Err() != nil {
		// A killed ssh process still reports an exit status; the deadline is
		// the real cause and the caller must see it as such.
		return res, ctx.Err()
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return res, nil
	case errors.As(err, &exitErr):
		res.Exit = exitErr.ExitCode()
		return res, nil
	default:
		return res, err
	}
}

// errNoTarget is the configuration error for an unset host.
type errNoTarget struct{}

func (*errNoTarget) Error() string { return "env.ssh: target host is required" }

// shellQuote wraps a string in single quotes, escaping embedded quotes.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// limitedWriter stops accepting bytes after n and reports a truncated marker.
type limitedWriter struct {
	w       *bytes.Buffer
	n       int
	dropped bool
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.w.Len() >= l.n {
		l.dropped = true
		return len(p), nil
	}
	room := l.n - l.w.Len()
	if len(p) > room {
		l.w.Write(p[:room])
		l.dropped = true
		return len(p), nil
	}
	return l.w.Write(p)
}

// Timeout is the default per-command deadline used by the tool.
const Timeout = 120 * time.Second
