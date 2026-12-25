package wfmcp

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginTrustMode is how strictly untrusted external plugins are treated.
const (
	TrustWarn    = wfconfig.PluginTrustWarn
	TrustEnforce = wfconfig.PluginTrustEnforce
)

// PluginIDForServer names one configured MCP server as a trustable plugin id.
func PluginIDForServer(server string) string { return "mcp." + server }

// CheckTrust reports which external plugins are untrusted. Under enforce it
// returns WF1013 listing every offender in one error, so one run surfaces all of
// them instead of the first.
func CheckTrust(mode string, trusted, external []string) ([]string, error) {
	if mode == "" {
		mode = TrustWarn
	}
	var untrusted []string
	for _, id := range external {
		if TrustedBy(trusted, id) {
			continue
		}
		untrusted = append(untrusted, id)
	}
	sort.Strings(untrusted)
	if mode != TrustEnforce || len(untrusted) == 0 {
		return untrusted, nil
	}
	return untrusted, &wfcore.WFError{
		Code: wfcore.WF1013, Op: "plugin_untrusted",
		Msg: fmt.Sprintf("untrusted external plugins: %s", strings.Join(untrusted, ", ")),
		Hint: fmt.Sprintf("add them to [plugins] trusted = [%s] or set [plugins.options.policy] plugin_trust = %q",
			quoteList(untrusted), TrustWarn),
	}
}

// quoteList renders ids as TOML-ish quoted strings for the hint.
func quoteList(ids []string) string {
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = strconv.Quote(id)
	}
	return strings.Join(q, ", ")
}

// TrustedBy matches an id against the trust list. A trailing ".*" is a prefix
// wildcard so `mcp.*` trusts every server; anything else must match exactly.
func TrustedBy(trusted []string, id string) bool {
	for _, t := range trusted {
		if t == id {
			return true
		}
		if strings.HasSuffix(t, ".*") {
			if strings.HasPrefix(id, strings.TrimSuffix(t, "*")) {
				return true
			}
			continue
		}
		if ok, err := path.Match(t, id); err == nil && ok {
			return true
		}
	}
	return false
}
