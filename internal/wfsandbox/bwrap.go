//go:build linux

package wfsandbox

import (
	"os"
	"os/exec"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// backend is bwrap on Linux: read-only root, writable session roots, fresh
// /dev and /proc, unshared network namespace when the policy denies network.
// Landlock and the seccomp net supervisor are stacked on top through a re-exec
// wrapper (see exec_linux.go).
func backend() wfcore.BackendName { return wfcore.BackendBwrap }

// available reports whether bwrap exists. A kernel without unprivileged user
// namespaces makes bwrap fail at spawn; Confine never falls back to unsandboxed.
func available() error {
	if _, err := exec.LookPath("bwrap"); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6102, Op: "sandbox_backend",
			Msg:  "bwrap is not installed on this host",
			Hint: "apt-get install bubblewrap, or use profile off with approval yolo"}
	}
	return nil
}

func confine(cmd *exec.Cmd, p wfcore.SandboxPolicy) error {
	p.WritableRoots = canonicalRoots(p.WritableRoots)

	if err := available(); err != nil {
		return err
	}
	useLandlock := landlockABI() >= 1
	useNet := len(p.NetAllow) > 0
	if useNet && p.NetDenyAll {
		return &wfcore.WFError{Code: wfcore.WF6100, Op: "sandbox_policy",
			Msg:  "net.deny_all_else = true conflicts with a non-empty net.allow",
			Hint: "set deny_all_else = false to use the per-host allowlist"}
	}
	if useNet && !seccompUserNotifAvailable() {
		return &wfcore.WFError{Code: wfcore.WF6100, Op: "sandbox_policy",
			Msg:  "this kernel lacks seccomp user notification, so a per-host net allowlist cannot be enforced",
			Hint: "use deny_all_else = true for a strict sandbox, or approve the net policy"}
	}
	args := []string{"bwrap",
		"--die-with-parent",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
	}
	for _, root := range p.WritableRoots {
		args = append(args, "--bind", root, root)
	}
	if p.NetDenyAll {
		args = append(args, "--unshare-net")
	}
	orig := append([]string(nil), cmd.Args...)
	if len(orig) == 0 {
		orig = []string{cmd.Path}
	}
	if useLandlock || useNet {
		exe, err := os.Executable()
		if err != nil {
			return &wfcore.WFError{Code: wfcore.WF6102, Op: "sandbox_backend",
				Msg: "cannot locate the sandbox wrapper binary: " + err.Error()}
		}
		// /tmp is a fresh tmpfs inside bwrap, so the wrapper binary is bound
		// there explicitly (a ro-bind root cannot get a new file at /).
		args = append(args, "--ro-bind", exe, wrapperInBwrap,
			"--", wrapperInBwrap, wrapperMode)
		if useLandlock {
			args = append(args, "--landlock")
		}
		for _, root := range p.WritableRoots {
			args = append(args, "--rw", root)
		}
		for _, allow := range p.NetAllow {
			args = append(args, "--allow", allow)
		}
		args = append(args, "--")
		args = append(args, orig...)
	} else {
		args = append(args, "--")
		args = append(args, orig...)
	}
	cmd.Path, _ = exec.LookPath("bwrap")
	cmd.Args = args
	return nil
}

// TestHookBwrapArgs exposes the bwrap arguments for unit tests.
func TestHookBwrapArgs(p wfcore.SandboxPolicy) ([]string, error) {
	cmd := &exec.Cmd{Path: "/bin/echo", Args: []string{"echo", "hi"}}
	if err := confine(cmd, p); err != nil {
		return nil, err
	}
	return cmd.Args, nil
}
