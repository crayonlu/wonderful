//go:build darwin

package wfsandbox

import (
	"fmt"
	"net"
	"os/exec"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const seatbeltPath = "/usr/bin/sandbox-exec"

// backend is macOS Seatbelt.
func backend() wfcore.BackendName { return wfcore.BackendSeatbelt }

// available reports whether sandbox-exec exists on this host.
func available() error {
	if _, err := exec.LookPath(seatbeltPath); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6102, Op: "sandbox_backend",
			Msg: "sandbox-exec is not available", Hint: "install the macOS command line tools"}
	}
	return nil
}

// confine rewrites cmd to run under sandbox-exec with the generated profile.
func confine(cmd *exec.Cmd, p wfcore.SandboxPolicy) error {
	p.WritableRoots = canonicalRoots(p.WritableRoots)

	if err := available(); err != nil {
		return err
	}
	cmd.Path = seatbeltPath
	cmd.Args = append([]string{"sandbox-exec", "-p", sbpl(p)}, cmd.Args...)
	return nil
}

// sbpl builds a Seatbelt profile. It denies by default, allows everything to be
// read, and opens writes only to the writable roots.
func sbpl(p wfcore.SandboxPolicy) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(deny default)\n")
	b.WriteString("(allow process-fork)\n(allow process-exec)\n")
	b.WriteString("(allow file-read*)\n")
	b.WriteString("(allow sysctl-read)\n")
	b.WriteString("(allow mach-lookup)\n")
	b.WriteString("(allow ipc-posix-shm)\n")
	b.WriteString("(allow signal (target same-sandbox))\n")
	for _, root := range p.WritableRoots {
		b.WriteString(fmt.Sprintf("(allow file-write* (subpath %q))\n", root))
	}
	for _, dev := range []string{"/dev/null", "/dev/zero", "/dev/urandom", "/dev/random", "/dev/tty"} {
		b.WriteString(fmt.Sprintf("(allow file-write* (literal %q))\n", dev))
	}
	switch {
	case p.NetDenyAll && len(p.NetAllow) == 0:
		b.WriteString("(deny network-outbound)\n")
	case len(p.NetAllow) > 0:
		for _, rule := range netRules(p.NetAllow) {
			b.WriteString(rule + "\n")
		}
	default:
		b.WriteString("(allow network-outbound)\n")
	}
	return b.String()
}

// netRules resolves each allow entry to concrete remote IPs and emits rules.
func netRules(allow []string) []string {
	var out []string
	for _, entry := range allow {
		host, port, ok := strings.Cut(entry, ":")
		if !ok {
			continue
		}
		ips, err := net.LookupIP(host)
		if err != nil {
			// A host we cannot resolve is not allowed to be contacted.
			out = append(out, fmt.Sprintf("(deny network-outbound (remote %s %s))", host, port))
			continue
		}
		for _, ip := range ips {
			out = append(out, fmt.Sprintf("(allow network-outbound (remote ip %q))", ip.String()+"/"+port))
		}
	}
	return out
}
