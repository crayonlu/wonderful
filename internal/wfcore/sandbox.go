package wfcore

import (
	"os/exec"
)

// SandboxProfile is one of the confinement tiers.
type SandboxProfile string

const (
	ProfileReadOnly   SandboxProfile = "read-only"
	ProfileWorkspace  SandboxProfile = "workspace"
	ProfileDangerFull SandboxProfile = "danger-full-access"
	ProfileOff        SandboxProfile = "off"
)

// BackendName identifies the OS confinement backend in use.
type BackendName string

const (
	BackendSeatbelt BackendName = "seatbelt" // macOS sandbox-exec
	BackendBwrap    BackendName = "bwrap"
	BackendNone     BackendName = "none"
)

// SandboxPolicy is the confinement plan for one command.
type SandboxPolicy struct {
	Profile       SandboxProfile
	WritableRoots []string
	NetAllow      []string
	NetDenyAll    bool
	// Unsupported lists capabilities this backend cannot enforce. A command
	// that needs one of them is refused rather than silently running unconfined.
	Unsupported []string
}

// Sandbox confines a command before it starts. It never spawns anything itself;
// the caller runs cmd.
type Sandbox interface {
	Plugin
	Backend() BackendName
	PolicyFor(caps CapabilityMask) (SandboxPolicy, error)
	// Confine rewrites cmd so its Start runs inside the policy. An error means
	// the command must not run unsandboxed.
	Confine(cmd *exec.Cmd, p SandboxPolicy) error
}

// SandboxSetter lets the shell plugin install a sandbox.
type SandboxSetter interface {
	SetSandbox(s Sandbox)
}
