package wfweb_test

import (
	"context"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfweb"
)

func TestBlockReasonSpecialRanges(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1":       true,
		"10.1.2.3":        true,
		"172.16.5.4":      true,
		"192.168.1.1":     true,
		"169.254.169.254": true,
		"100.64.0.1":      true,
		"0.0.0.0":         true,
		"192.0.2.10":      true,
		"198.51.100.7":    true,
		"203.0.113.9":     true,
		"198.18.0.1":      true,
		"224.0.0.1":       true,
		"255.255.255.255": true,
		"::1":             true,
		"fc00::1":         true,
		"fe80::1":         true,
		"2001:db8::1":     true,
		"2002:7f00:1::":   true,
		"64:ff9b::7f00:1": true,
		"1.1.1.1":         false,
		"8.8.8.8":         false,
		"2606:4700::1111": false,
	}
	for ip, blocked := range cases {
		got := wfweb.TestBlockReason(ip) != ""
		if got != blocked {
			t.Errorf("TestBlockReason(%q)=%v want blocked=%v", ip, got, blocked)
		}
	}
}

func TestValidateHostLoopbackPolicy(t *testing.T) {
	ctx := context.Background()
	err := wfweb.TestValidateHost(ctx, "127.0.0.1", false)
	if wfcore.CodeOf(err) != wfcore.WF3802 {
		t.Fatalf("blocked literal: err = %v", err)
	}
	if err := wfweb.TestValidateHost(ctx, "127.0.0.1", true); err != nil {
		t.Fatalf("allow_local loopback: %v", err)
	}
	if err := wfweb.TestValidateHost(ctx, "localhost", true); err != nil {
		t.Fatalf("allow_local localhost: %v", err)
	}
	if err := wfweb.TestValidateHost(ctx, "localhost", false); wfcore.CodeOf(err) != wfcore.WF3802 {
		t.Fatalf("localhost must be blocked by default: err = %v", err)
	}
	err = wfweb.TestValidateHost(ctx, "10.0.0.5", true)
	if wfcore.CodeOf(err) != wfcore.WF3802 {
		t.Fatalf("allow_local must not open RFC1918: err = %v", err)
	}
}

func TestValidateHostPublic(t *testing.T) {
	// 1.1.1.1 is a public literal and needs no DNS.
	if err := wfweb.TestValidateHost(context.Background(), "1.1.1.1", false); err != nil {
		t.Fatalf("public literal rejected: %v", err)
	}
}

func TestFetchBlocksPrivateByDefault(t *testing.T) {
	cfg := wfweb.DefaultConfig()
	cfg.AllowLocal = false
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: "http://127.0.0.1:9/"})
	if wfcore.CodeOf(err) != wfcore.WF3802 {
		t.Fatalf("err = %v, want WF3802", err)
	}
}

func TestFetchUnsupportedScheme(t *testing.T) {
	cfg := wfweb.DefaultConfig()
	cfg.AllowLocal = true
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: "file:///etc/passwd"})
	if wfcore.CodeOf(err) != wfcore.WF3806 {
		t.Fatalf("err = %v, want WF3806", err)
	}
}

func TestFetchURLTooLong(t *testing.T) {
	cfg := wfweb.DefaultConfig()
	cfg.AllowLocal = true
	cfg.MaxURLLength = 10
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: "http://127.0.0.1/very/long"})
	if wfcore.CodeOf(err) != wfcore.WF3801 {
		t.Fatalf("err = %v, want WF3801", err)
	}
}

func TestFetchRejectsCredentialsInURL(t *testing.T) {
	cfg := wfweb.DefaultConfig()
	cfg.AllowLocal = true
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: "http://user:pass@127.0.0.1:9/"})
	if wfcore.CodeOf(err) != wfcore.WF3801 || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("err = %v, want WF3801 credentials", err)
	}
}
