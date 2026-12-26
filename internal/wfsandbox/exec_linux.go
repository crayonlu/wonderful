//go:build linux

package wfsandbox

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// The Linux backend stacks two confinement layers inside bwrap's namespaces
// (0502 AC-01):
//
//   - Landlock: the command may read everywhere and write only the policy's
//     writable roots plus bwrap's fresh /dev and /tmp (BF-0502-LANDLOCK).
//   - seccomp user notification: connect/sendto/sendmsg destinations are
//     checked against the net allowlist by a supervisor process, because
//     bwrap and Landlock cannot filter by host (BF-0502-NET-PERHOST).
//
// Both run in a re-exec of the current binary (bwrap has no pre-exec hook):
// `__wf_sandbox_exec` is the supervisor (or, without a net allowlist, applies
// Landlock and execs directly); `__wf_sandbox_child` installs the seccomp
// filter, hands its listener fd to the supervisor, applies Landlock and execs
// the real command.

const (
	wrapperMode    = "__wf_sandbox_exec"
	childMode      = "__wf_sandbox_child"
	wrapperInBwrap = "/tmp/.__wf_sandbox_exec"
)

func init() {
	if len(os.Args) >= 2 && os.Args[1] == wrapperMode {
		os.Exit(runWrapper(os.Args[2:]))
	}
	if len(os.Args) >= 2 && os.Args[1] == childMode {
		os.Exit(runChild(os.Args[2:]))
	}
}

// wrapSpec is the wrapper's argv contract:
// [--landlock] [--rw PATH]... [--allow HOST:PORT]... -- CMD [ARGS...]
type wrapSpec struct {
	landlock bool
	rw       []string
	allow    []string
	argv     []string
}

func parseWrapSpec(args []string) (wrapSpec, error) {
	var s wrapSpec
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--landlock":
			s.landlock = true
		case "--rw":
			i++
			if i >= len(args) {
				return s, fmt.Errorf("--rw needs a path")
			}
			s.rw = append(s.rw, args[i])
		case "--allow":
			i++
			if i >= len(args) {
				return s, fmt.Errorf("--allow needs host:port")
			}
			s.allow = append(s.allow, args[i])
		case "--":
			s.argv = args[i+1:]
			if len(s.argv) == 0 {
				return s, fmt.Errorf("missing command after --")
			}
			return s, nil
		default:
			return s, fmt.Errorf("unknown wrapper option %q", args[i])
		}
	}
	return s, fmt.Errorf("missing -- before the command")
}

func wrapFail(err error) {
	fmt.Fprintln(os.Stderr, "wf sandbox:", err)
}

func runWrapper(args []string) int {
	// Landlock and seccomp are per-thread attributes: stay on this OS thread
	// until exec so the command inherits them.
	runtime.LockOSThread()
	spec, err := parseWrapSpec(args)
	if err != nil {
		wrapFail(err)
		return 126
	}
	if len(spec.allow) == 0 {
		if spec.landlock {
			if err := applyLandlock(spec.rw); err != nil {
				wrapFail(err)
				return 126
			}
		}
		return execCommand(spec.argv)
	}
	return supervise(spec)
}

func execCommand(argv []string) int {
	if err := unix.Exec(argv[0], argv, os.Environ()); err != nil {
		wrapFail(err)
		return 126
	}
	return 0
}

// supervise starts the child with the seccomp listener, receives the listener
// fd over the handshake socket, then answers every network syscall until the
// child exits.
func supervise(spec wrapSpec) int {
	exe, err := os.Executable()
	if err != nil {
		wrapFail(err)
		return 126
	}
	sv, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		wrapFail(err)
		return 126
	}
	childArgs := []string{childMode}
	if spec.landlock {
		childArgs = append(childArgs, "--landlock")
	}
	for _, r := range spec.rw {
		childArgs = append(childArgs, "--rw", r)
	}
	for _, a := range spec.allow {
		childArgs = append(childArgs, "--allow", a)
	}
	childArgs = append(childArgs, "--")
	childArgs = append(childArgs, spec.argv...)

	c := exec.Command(exe, childArgs...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	childSock := os.NewFile(uintptr(sv[1]), "wf-sandbox-child-sock")
	c.ExtraFiles = []*os.File{childSock} // becomes fd 3 in the child
	if err := c.Start(); err != nil {
		_ = childSock.Close()
		_ = unix.Close(sv[0])
		wrapFail(err)
		return 126
	}
	_ = childSock.Close()
	parentSock := os.NewFile(uintptr(sv[0]), "wf-sandbox-parent-sock")
	lfd, err := receiveListener(parentSock, c.Process.Pid)
	_ = parentSock.Close()
	if err != nil {
		wrapFail(err)
		_ = c.Process.Kill()
		_ = c.Wait()
		return 126
	}
	go superviseLoop(lfd, resolveNetAllow(spec.allow))
	return exitCode(c.Wait())
}

// receiveListener reads the listener fd number the child wrote, duplicates the
// fd out of the child with pidfd_getfd, and acks so the child may exec.
func receiveListener(sock *os.File, childPID int) (int, error) {
	var buf [4]byte
	if _, err := sock.Read(buf[:]); err != nil {
		return -1, fmt.Errorf("read listener fd number: %w", err)
	}
	fdNum := int(binary.LittleEndian.Uint32(buf[:]))
	pidfd, err := unix.PidfdOpen(childPID, 0)
	if err != nil {
		return -1, fmt.Errorf("pidfd_open: %w", err)
	}
	defer unix.Close(pidfd)
	lfd, err := unix.PidfdGetfd(pidfd, fdNum, 0)
	if err != nil {
		return -1, fmt.Errorf("pidfd_getfd: %w", err)
	}
	if _, err := sock.Write([]byte{1}); err != nil {
		unix.Close(lfd)
		return -1, fmt.Errorf("handshake ack: %w", err)
	}
	return lfd, nil
}

// runChild installs the seccomp filter (when a net allowlist is present),
// hands the listener to the supervisor, applies Landlock and execs the command.
func runChild(args []string) int {
	runtime.LockOSThread()
	spec, err := parseWrapSpec(args)
	if err != nil {
		wrapFail(err)
		return 126
	}
	const handshakeFD = 3
	if len(spec.allow) > 0 {
		lfd, err := installSeccompListener()
		if err != nil {
			wrapFail(err)
			return 126
		}
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(lfd))
		if _, err := unix.Write(handshakeFD, buf[:]); err != nil {
			wrapFail(err)
			return 126
		}
		var ack [1]byte
		if _, err := unix.Read(handshakeFD, ack[:]); err != nil {
			wrapFail(err)
			return 126
		}
		_ = unix.Close(lfd)
	}
	_ = unix.Close(handshakeFD)
	if spec.landlock {
		if err := applyLandlock(spec.rw); err != nil {
			wrapFail(err)
			return 126
		}
	}
	return execCommand(spec.argv)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				return 128 + int(ws.Signal())
			}
			return ws.ExitStatus()
		}
	}
	return 126
}
