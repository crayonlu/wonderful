package wfmcp_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// AC-05: enforce refuses to start with untrusted external plugins; warn reports
// them and keeps going.
func TestCheckTrustEnforceAndWarn(t *testing.T) {
	external := []string{"mcp.github", "mcp.linear"}

	untrusted, err := wfmcp.CheckTrust(wfmcp.TrustWarn, []string{"mcp.github"}, external)
	if err != nil {
		t.Fatalf("warn must not fail: %v", err)
	}
	if len(untrusted) != 1 || untrusted[0] != "mcp.linear" {
		t.Fatalf("untrusted = %v, want [mcp.linear]", untrusted)
	}

	_, err = wfmcp.CheckTrust(wfmcp.TrustEnforce, []string{"mcp.github"}, external)
	if err == nil {
		t.Fatal("enforce must fail on an untrusted plugin")
	}
	var wf *wfcore.WFError
	if !errors.As(err, &wf) || wf.Code != wfcore.WF1013 {
		t.Fatalf("error = %v, want WF1013", err)
	}
	// Both offenders appear in one error, not just the first.
	if !strings.Contains(wf.Msg, "mcp.linear") {
		t.Fatalf("error must name every offender: %q", wf.Msg)
	}
}

func TestCheckTrustEnforcePassesWhenAllTrusted(t *testing.T) {
	untrusted, err := wfmcp.CheckTrust(wfmcp.TrustEnforce, []string{"mcp.github", "mcp.linear"},
		[]string{"mcp.github", "mcp.linear"})
	if err != nil || len(untrusted) != 0 {
		t.Fatalf("untrusted=%v err=%v, want clean", untrusted, err)
	}
}

func TestTrustedByWildcardAndExact(t *testing.T) {
	cases := []struct {
		list []string
		id   string
		want bool
	}{
		{[]string{"mcp.github"}, "mcp.github", true},
		{[]string{"mcp.github"}, "mcp.github2", false},
		{[]string{"mcp.*"}, "mcp.anything", true},
		{[]string{"mcp.*"}, "provider.goai", false},
		{[]string{"*"}, "mcp.x", true},
	}
	for _, c := range cases {
		if got := wfmcp.TrustedBy(c.list, c.id); got != c.want {
			t.Errorf("TrustedBy(%v, %q) = %t, want %t", c.list, c.id, got, c.want)
		}
	}
}
