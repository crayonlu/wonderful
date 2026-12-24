package wfsandbox

import (
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Options is the frozen sandbox configuration.
type Options struct {
	Profile       wfcore.SandboxProfile
	WritableRoots []string
	NetAllow      []string
	NetDenyAll    bool
	Workspace     string
}

// PolicyFor derives the confinement plan from a plugin's declared capabilities.
// The capability mask can only narrow the configured profile, never widen it.
func (o Options) PolicyFor(caps wfcore.CapabilityMask) (wfcore.SandboxPolicy, error) {
	switch o.Profile {
	case wfcore.ProfileOff:
		return wfcore.SandboxPolicy{Profile: wfcore.ProfileOff}, nil
	case wfcore.ProfileDangerFull:
		return wfcore.SandboxPolicy{Profile: wfcore.ProfileDangerFull}, nil
	case wfcore.ProfileReadOnly, wfcore.ProfileWorkspace:
	default:
		return wfcore.SandboxPolicy{}, &wfcore.WFError{Code: wfcore.WF6100, Op: "sandbox_profile",
			Msg: "unknown sandbox profile " + string(o.Profile)}
	}

	p := wfcore.SandboxPolicy{Profile: o.Profile, NetDenyAll: true}
	// Network opens only when both the plugin declares it and the config permits
	// it (either per-host allowlist or deny_all_else = false). Declaring network
	// never overrides an admin deny default.
	if caps.Has(wfcore.CapNetEgress) {
		if len(o.NetAllow) > 0 {
			p.NetAllow = append([]string(nil), o.NetAllow...)
			p.NetDenyAll = false
		} else if !o.NetDenyAll {
			p.NetDenyAll = false
		}
	}

	if o.Profile == wfcore.ProfileWorkspace {
		roots := append([]string(nil), o.WritableRoots...)
		if len(roots) == 0 && o.Workspace != "" {
			roots = []string{o.Workspace}
		}
		if !caps.Has(wfcore.CapFSWrite) {
			roots = nil
		}
		p.WritableRoots = canonicalRoots(dedupe(roots))
	}
	return p, nil
}

// canonicalRoots resolves symlinks because Seatbelt matches the resolved path
// (on macOS /tmp is /private/tmp) and bwrap binds the literal path.
func canonicalRoots(in []string) []string {
	out := make([]string, 0, len(in))
	for _, r := range in {
		if resolved, err := filepath.EvalSymlinks(r); err == nil {
			out = append(out, resolved)
			continue
		}
		out = append(out, r)
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// RequiresYolo reports whether the configuration turns confinement off. The
// plugin refuses to start in that case unless approval is yolo, so "no sandbox"
// is never mistaken for "approval still protects you".
func (o Options) RequiresYolo() bool { return o.Profile == wfcore.ProfileOff }
