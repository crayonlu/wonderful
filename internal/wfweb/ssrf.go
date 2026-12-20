package wfweb

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// blockedPrefixes are the non-global IPv4/IPv6 ranges a fetch must never reach.
// loopback/private/link-local are covered by netip's helpers; these fill the
// remaining special-purpose ranges (CGNAT, TEST-NET, benchmarking, 6to4...).
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("192.88.99.0/24"),  // 6to4 relay anycast
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("224.0.0.0/4"),     // multicast
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved + broadcast
	netip.MustParsePrefix("100::/64"),        // discard-only
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("2001:10::/28"),    // ORCHID
	netip.MustParsePrefix("2002::/16"),       // 6to4
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64
}

// blockReason returns a short reason when ip is not a globally routable
// address, or "" when it is allowed.
func blockReason(ip netip.Addr) string {
	if !ip.IsValid() {
		return "invalid"
	}
	ip = ip.Unmap()
	switch {
	case ip.IsUnspecified():
		return "unspecified"
	case ip.IsLoopback():
		return "loopback"
	case ip.IsPrivate():
		return "private"
	case ip.IsLinkLocalUnicast():
		return "link-local"
	case ip.IsLinkLocalMulticast() || ip.IsMulticast():
		return "multicast"
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return p.String()
		}
	}
	return ""
}

// AddressPolicy is the fail-closed SSRF gate. It validates every resolved
// address before a connection and is re-run on every redirect hop.
type AddressPolicy struct {
	AllowLocal bool
}

// validateHost resolves host and rejects the request if any resolved address is
// non-public. allow_local only opens explicit loopback literals; a public name
// that resolves to loopback stays blocked (DNS rebinding).
func (p AddressPolicy) validateHost(ctx context.Context, host string) error {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return webErr(wfcore.WF3801, "invalid_url", "URL has no host", "")
	}
	if p.AllowLocal && host == "localhost" {
		return nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return p.checkLiteral(host, ip)
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return webErr(wfcore.WF3802, "dns_lookup", fmt.Sprintf("resolve %q: %v", host, err), "")
	}
	if len(addrs) == 0 {
		return webErr(wfcore.WF3802, "dns_lookup", fmt.Sprintf("resolve %q: no addresses", host), "")
	}
	for _, ip := range addrs {
		if reason := blockReason(ip); reason != "" {
			return webErr(wfcore.WF3802, "blocked_address",
				fmt.Sprintf("%s resolves to blocked address %s (%s)", host, ip, reason),
				"web_fetch refuses non-public addresses by default")
		}
	}
	return nil
}

func (p AddressPolicy) checkLiteral(host string, ip netip.Addr) error {
	reason := blockReason(ip)
	if reason == "" {
		return nil
	}
	if p.AllowLocal && ip.Unmap().IsLoopback() {
		return nil
	}
	return webErr(wfcore.WF3802, "blocked_address",
		fmt.Sprintf("%s is a blocked address (%s)", host, reason),
		"set allow_local = true only for deliberate local targets")
}

// policyDialer re-validates the destination at connect time and dials the
// already-checked IPs, closing the DNS-rebinding window between lookup and
// connect.
type policyDialer struct {
	policy AddressPolicy
	dialer net.Dialer
}

func (d policyDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if d.policy.AllowLocal && host == "localhost" {
		return d.dialer.DialContext(ctx, network, address)
	}
	if ip, perr := netip.ParseAddr(host); perr == nil {
		if err := d.policy.checkLiteral(host, ip); err != nil {
			return nil, err
		}
		ips = []netip.Addr{ip}
	} else {
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, webErr(wfcore.WF3802, "dns_lookup", fmt.Sprintf("resolve %q: %v", host, err), "")
		}
		for _, ip := range ips {
			if reason := blockReason(ip); reason != "" {
				return nil, webErr(wfcore.WF3802, "blocked_address",
					fmt.Sprintf("%s resolves to blocked address %s (%s)", host, ip, reason), "")
			}
		}
	}
	var lastErr error
	for _, ip := range ips {
		conn, derr := d.dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func webErr(code wfcore.WFCode, op, msg, hint string) *wfcore.WFError {
	return &wfcore.WFError{Code: code, Op: op, Msg: msg, Hint: hint}
}

// TestBlockReason exposes the classifier to the external tests/ tree.
func TestBlockReason(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "invalid"
	}
	return blockReason(a)
}

// TestValidateHost exposes the resolver gate to the external tests/ tree.
func TestValidateHost(ctx context.Context, host string, allowLocal bool) error {
	return AddressPolicy{AllowLocal: allowLocal}.validateHost(ctx, host)
}
