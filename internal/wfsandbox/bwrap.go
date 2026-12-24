//go:build linux

package wfsandbox

import (
	"os/exec"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// backend is bwrap on Linux: read-only root, writable session roots, fresh
// /dev and /proc, unshared network namespace when the policy denies network.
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
	} else if len(p.NetAllow) > 0 {
		// bwrap can deny all networking but cannot filter by host; running with
		// network enabled would silently allow hosts outside the allowlist.
		return &wfcore.WFError{Code: wfcore.WF6100, Op: "sandbox_policy",
			Msg:  "a per-host net allowlist cannot be enforced by bwrap",
			Hint: "use deny_all_else = true for a strict sandbox, or approve the net policy"}
	}
	args = append(args, "--")
	orig := append([]string(nil), cmd.Args...)
	if len(orig) == 0 {
		orig = []string{cmd.Path}
	}
	cmd.Path, _ = exec.LookPath("bwrap")
	cmd.Args = append(args, orig...)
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
