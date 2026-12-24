//go:build !darwin && !linux

package wfsandbox

import (
	"os/exec"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// backend is none on platforms without a confinement backend (for example
// Windows). The sandbox refuses to run confined profiles here (WF6102).
func backend() wfcore.BackendName { return wfcore.BackendNone }

func available() error {
	return &wfcore.WFError{Code: wfcore.WF6102, Op: "sandbox_backend",
		Msg: "this operating system has no confinement backend"}
}

func confine(cmd *exec.Cmd, p wfcore.SandboxPolicy) error { return available() }
