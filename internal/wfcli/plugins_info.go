package wfcli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// pluginView is the auditable description of one plugin. It backs `plugins
// info`, `plugins audit` and `plugins manifest` so all three tell the same story
// (issue 1101 D2/D4).
type pluginView struct {
	ID               string             `json:"id"`
	Version          string             `json:"version"`
	Kind             string             `json:"kind"`
	ABI              uint32             `json:"abi"`
	Requires         []string           `json:"requires,omitempty"`
	RequiresOptional []string           `json:"requires_optional,omitempty"`
	Features         []string           `json:"features,omitempty"`
	Permissions      wfcore.Permissions `json:"permissions"`
	External         bool               `json:"external"`
	ConfigSchema     json.RawMessage    `json:"config_schema"`
	Issue            string             `json:"issue,omitempty"`
	State            string             `json:"state,omitempty"`
	Reason           string             `json:"reason,omitempty"`
	Trusted          *bool              `json:"trusted,omitempty"`
}

func buildPluginViews() []pluginView {
	metas := wfcore.RegisteredMeta()
	out := make([]pluginView, 0, len(metas))
	for _, m := range metas {
		feats := m.Features.Names()
		if feats == nil {
			feats = []string{}
		}
		out = append(out, pluginView{
			ID: string(m.ID), Version: m.Version, Kind: string(m.Kind), ABI: m.ABI,
			Requires: toStrings(m.Requires), RequiresOptional: toStrings(m.RequiresOptional),
			Features: feats, Permissions: m.Permissions, External: m.Permissions.External(),
			ConfigSchema: wfconfig.SchemaFor(string(m.ID)),
			Issue:        findIssueFile(string(m.ID)),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// findIssueFile maps a plugin id to its spec file when the repository is the
// working directory. It is best-effort: a released binary has no issues/ tree
// and simply omits the field.
func findIssueFile(id string) string {
	entries, err := os.ReadDir("issues")
	if err != nil {
		return ""
	}
	needle := "`" + id + "`"
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		b, rerr := os.ReadFile(filepath.Join("issues", e.Name()))
		if rerr != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "| 插件 id |") && strings.Contains(line, needle) {
				return "issues/" + e.Name()
			}
		}
	}
	return ""
}

func cmdPluginsInfo(args []string, stdout, stderr io.Writer) int {
	jsonOut := false
	var id string
	for _, a := range args {
		switch {
		case a == "--json":
			jsonOut = true
		case !strings.HasPrefix(a, "-") && id == "":
			id = a
		}
	}
	if id == "" {
		fmt.Fprintln(stderr, "usage: wf plugins info <id> [--json]")
		return 2
	}
	var view *pluginView
	for _, v := range buildPluginViews() {
		if v.ID == id {
			vv := v
			view = &vv
			break
		}
	}
	if view == nil {
		fmt.Fprintf(stderr, "wf plugins: unknown plugin %q\n", id)
		fmt.Fprintln(stderr, "run `wf plugins list` for the built-in set")
		return 1
	}
	// Enablement and trust come from the same config `wf run` would use.
	if ep, err := loadOrEmpty(""); err == nil {
		if g, gerr := wfcore.NewResolvedGraph(ep); gerr == nil {
			if reason, ok := pluginReason(ep, g, wfcore.PluginID(id)); ok {
				view.State, view.Reason = "enabled", reason
			} else {
				view.State = "disabled"
			}
		}
	}

	if jsonOut {
		b, _ := json.MarshalIndent(view, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "id           %s\n", view.ID)
	fmt.Fprintf(stdout, "kind         %s\n", view.Kind)
	fmt.Fprintf(stdout, "version      %s (abi %d)\n", view.Version, view.ABI)
	if view.State != "" {
		fmt.Fprintf(stdout, "state        %s (%s)\n", view.State, view.Reason)
	}
	if len(view.Requires) > 0 {
		fmt.Fprintf(stdout, "requires     %s\n", strings.Join(view.Requires, ", "))
	}
	if len(view.RequiresOptional) > 0 {
		fmt.Fprintf(stdout, "optional     %s\n", strings.Join(view.RequiresOptional, ", "))
	}
	if len(view.Features) > 0 {
		fmt.Fprintf(stdout, "features     %s\n", strings.Join(view.Features, ", "))
	}
	fmt.Fprintf(stdout, "permissions  %s\n", describePermissions(view.Permissions))
	if view.Trusted != nil {
		fmt.Fprintf(stdout, "trusted      %t\n", *view.Trusted)
	}
	if view.Issue != "" {
		fmt.Fprintf(stdout, "issue        %s\n", view.Issue)
	}
	fmt.Fprintf(stdout, "config       %s\n", indentJSON(view.ConfigSchema, "             "))
	return 0
}

func describePermissions(p wfcore.Permissions) string {
	if p.Empty() {
		return "none"
	}
	var parts []string
	if len(p.FSRead) > 0 {
		parts = append(parts, "fs.read="+strings.Join(p.FSRead, ","))
	}
	if len(p.FSWrite) > 0 {
		parts = append(parts, "fs.write="+strings.Join(p.FSWrite, ","))
	}
	if len(p.NetHosts) > 0 {
		parts = append(parts, "net="+strings.Join(p.NetHosts, ","))
	}
	if p.Exec {
		parts = append(parts, "exec")
	}
	if p.Secrets {
		parts = append(parts, "secrets")
	}
	return strings.Join(parts, " ")
}

func indentJSON(raw json.RawMessage, pad string) string {
	if len(raw) == 0 {
		return "(none)"
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return string(raw)
	}
	return strings.ReplaceAll(string(b), "\n", "\n"+pad)
}

// wfmcpTrusted applies the same matching rule the MCP gate uses.
func wfmcpTrusted(trusted []string, id string) bool {
	for _, t := range trusted {
		if t == id {
			return true
		}
		if strings.HasSuffix(t, ".*") && strings.HasPrefix(id, strings.TrimSuffix(t, "*")) {
			return true
		}
	}
	return false
}

func resolveConfigPath(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if p := os.Getenv("WF_CONFIG"); p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		user := filepath.Join(home, ".wonderful", "config.toml")
		if _, err := os.Stat(user); err == nil {
			return user
		}
	}
	return ""
}

// auditRow is one line of `wf plugins audit`. External reach of a built-in
// plugin is curated at compile time; trust gates the plugins a user configures
// (MCP servers), which is why those appear as their own rows.
type auditRow struct {
	ID          string             `json:"id"`
	Kind        string             `json:"kind"`
	Builtin     bool               `json:"builtin"`
	Trust       string             `json:"trust"`
	Permissions wfcore.Permissions `json:"permissions"`
}

func cmdPluginsAudit(args []string, stdout, stderr io.Writer) int {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}
	cfgPath := resolveConfigPath("")
	mode, trusted := wfconfig.PluginTrust(cfgPath)
	var rows []auditRow
	untrusted := 0
	for _, v := range buildPluginViews() {
		if !v.External {
			continue
		}
		rows = append(rows, auditRow{ID: v.ID, Kind: v.Kind, Builtin: true, Trust: "built-in", Permissions: v.Permissions})
	}
	for _, name := range configuredMCPServers(cfgPath) {
		id := "mcp." + name
		ok := wfmcpTrusted(trusted, id)
		trust := "trusted"
		if !ok {
			trust = "UNTRUSTED"
			untrusted++
		}
		rows = append(rows, auditRow{
			ID: id, Kind: "external", Trust: trust,
			Permissions: wfcore.Permissions{NetHosts: []string{"*"}, Exec: true},
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	if jsonOut {
		payload := map[string]any{"plugin_trust": mode, "untrusted": untrusted, "plugins": rows}
		b, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "plugin_trust = %s   untrusted external plugins: %d\n\n", mode, untrusted)
	fmt.Fprintf(stdout, "%-22s %-10s %-11s %s\n", "ID", "KIND", "TRUST", "PERMISSIONS")
	for _, r := range rows {
		fmt.Fprintf(stdout, "%-22s %-10s %-11s %s\n", r.ID, r.Kind, r.Trust, describePermissions(r.Permissions))
	}
	if untrusted > 0 {
		fmt.Fprintf(stderr, "\n%d untrusted external plugin(s); add them to [plugins] trusted or set plugin_trust = \"warn\"\n", untrusted)
	}
	return 0
}

// configuredMCPServers lists the [mcp.servers] names the config would spawn.
func configuredMCPServers(path string) []string {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if err := toml.Unmarshal(b, &doc); err != nil {
		return nil
	}
	sec, _ := doc["mcp"].(map[string]any)
	raw, _ := sec["servers"].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		e, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if name, ok := e["name"].(string); ok && name != "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func cmdPluginsManifest(args []string, stdout io.Writer) int {
	for _, a := range args {
		if a == "--json" {
			// --json is the only format; accept it for symmetry with the rest.
			break
		}
	}
	views := buildPluginViews()
	payload := map[string]any{
		"schema":  "wf.plugins.manifest.v1",
		"abi":     wfcore.PluginABI,
		"plugins": views,
	}
	b, _ := json.MarshalIndent(payload, "", "  ")
	fmt.Fprintln(stdout, string(b))
	return 0
}

// pluginReason explains why an id is in the resolved graph.
func pluginReason(ep *wfcore.EnabledPlugins, g *wfcore.ResolvedGraph, id wfcore.PluginID) (string, bool) {
	if id == wfcore.CoreRegistryID || id == wfcore.CoreControlID {
		return "kernel", true
	}
	for _, d := range ep.Disable {
		if d == id {
			return "disabled", false
		}
	}
	for _, e := range ep.Enable {
		if e == id {
			return "enable", true
		}
	}
	if ep.Preset != "" {
		if ids, ok := wfcore.PresetPlugins(ep.Preset); ok {
			for _, pid := range ids {
				if pid == id {
					return "preset:" + ep.Preset, true
				}
			}
		}
	}
	for _, o := range g.Order() {
		if o == id {
			return "dependency", true
		}
	}
	return "off", false
}

func cmdPluginsPlan(args []string, stdout, stderr io.Writer) int {
	cfgPath, jsonOut := parseGraphArgs(args)
	ep, err := loadOrEmpty(cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	g, err := wfcore.NewResolvedGraph(ep)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var rows []planRow
	for _, v := range buildPluginViews() {
		reason, on := pluginReason(ep, g, wfcore.PluginID(v.ID))
		state := "disabled"
		if on {
			state = "enabled"
		}
		rows = append(rows, planRow{ID: v.ID, Kind: v.Kind, State: state, Reason: reason})
	}
	man := g.Manifest()
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })

	if jsonOut {
		payload := map[string]any{
			"preset":           ep.Preset,
			"enabled":          len(rows) - countDisabled(rows),
			"nodes":            g.NodeCount(),
			"missing_optional": toStrings(man.MissingOptional),
			"plugins":          rows,
		}
		b, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "preset=%s nodes=%d\n\n", ep.Preset, g.NodeCount())
	fmt.Fprintf(stdout, "%-22s %-10s %s\n", "ID", "STATE", "REASON")
	for _, r := range rows {
		fmt.Fprintf(stdout, "%-22s %-10s %s\n", r.ID, r.State, r.Reason)
	}
	if len(man.MissingOptional) > 0 {
		fmt.Fprintf(stdout, "\nmissing optional: %s\n", strings.Join(toStrings(man.MissingOptional), ", "))
	}
	return 0
}

// planRow is one line of `wf plugins plan`.
type planRow struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

func countDisabled(rows []planRow) int {
	n := 0
	for _, r := range rows {
		if r.State == "disabled" {
			n++
		}
	}
	return n
}
