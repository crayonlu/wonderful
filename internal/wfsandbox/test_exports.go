package wfsandbox

import (
	"os/exec"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// NewForTest builds a Sandbox with an injected confinement function or failure,
// so fail-closed behaviour can be tested without removing host binaries.
func NewForTest(o Options, confineFn func(*exec.Cmd, wfcore.SandboxPolicy) error, failErr error) wfcore.Sandbox {
	p := &sandboxPlugin{opts: o, backend: backend(), confine: confineFn, forceErr: failErr}
	if confineFn == nil {
		p.confine = confine
	}
	return p
}

// WithObserver attaches an observer to a test sandbox.
func WithObserver(s wfcore.Sandbox, fn func(wfcore.CapabilityEvent)) {
	if p, ok := s.(*sandboxPlugin); ok {
		p.observer = fn
	}
}
