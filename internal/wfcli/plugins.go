package wfcli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type pluginListItem struct {
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	Kind     string   `json:"kind"`
	Requires []string `json:"requires"`
	Features []string `json:"features"`
	State    string   `json:"state"`
}

func toStrings(ids []wfcore.PluginID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(id))
	}
	return out
}

func listPluginItems() []pluginListItem {
	metas := wfcore.RegisteredMeta()
	out := make([]pluginListItem, 0, len(metas))
	for _, m := range metas {
		f := m.Features.Names()
		if f == nil {
			f = []string{}
		}
		out = append(out, pluginListItem{
			ID: string(m.ID), Version: m.Version, Kind: string(m.Kind),
			Requires: toStrings(m.Requires), Features: f, State: "available",
		})
	}
	return out
}

func runPlugins(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "wf plugins: expected list|info|audit|manifest|plan|graph|check|diff")
		return 2
	}
	switch args[0] {
	case "list":
		return cmdPluginsList(args[1:], stdout)
	case "info":
		return cmdPluginsInfo(args[1:], stdout, stderr)
	case "audit":
		return cmdPluginsAudit(args[1:], stdout, stderr)
	case "manifest":
		return cmdPluginsManifest(args[1:], stdout)
	case "plan":
		return cmdPluginsPlan(args[1:], stdout, stderr)
	case "graph":
		return cmdPluginsGraph(args[1:], stdout, stderr)
	case "check":
		return cmdPluginsCheck(args[1:], stdout, stderr)
	case "diff":
		return cmdPluginsDiff(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "wf plugins: unknown subcommand %q\n", args[0])
		return 2
	}
}

func cmdPluginsList(args []string, stdout io.Writer) int {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}
	items := listPluginItems()
	if jsonOut {
		b, _ := json.MarshalIndent(items, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	for _, it := range items {
		fmt.Fprintf(stdout, "%-22s %-14s %s\n", it.ID, it.Version, it.Kind)
	}
	return 0
}

func parseGraphArgs(args []string) (cfgPath string, jsonOut bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json":
			jsonOut = true
		case a == "--config" && i+1 < len(args):
			cfgPath = args[i+1]
			i++
		case !strings.HasPrefix(a, "-") && cfgPath == "":
			cfgPath = a
		}
	}
	return cfgPath, jsonOut
}

// loadOrEmpty resolves the plugin set the way `wf run` would: an explicit
// --config, then WF_CONFIG, then the user config file, then the headless preset.
// A diagnostic graph that showed only the kernel would misrepresent the graph
// the harness actually builds.
func loadOrEmpty(cfgPath string) (*wfcore.EnabledPlugins, error) {
	if cfgPath != "" {
		return LoadEnabledPlugins(cfgPath)
	}
	if p := os.Getenv("WF_CONFIG"); p != "" {
		return LoadEnabledPlugins(p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		user := filepath.Join(home, ".wonderful", "config.toml")
		if _, err := os.Stat(user); err == nil {
			ep, lerr := LoadEnabledPlugins(user)
			if lerr != nil {
				return nil, lerr
			}
			if ep.Preset == "" {
				ep.Preset = "headless"
			}
			return ep, nil
		}
	}
	return &wfcore.EnabledPlugins{Preset: "headless"}, nil
}

func cmdPluginsGraph(args []string, stdout, stderr io.Writer) int {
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
	if jsonOut {
		b, _ := g.ManifestJSON()
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "graph: %d nodes\n", g.NodeCount())
	for _, id := range g.Order() {
		fmt.Fprintln(stdout, id)
	}
	return 0
}

func cmdPluginsCheck(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: wf plugins check FILE")
		return 2
	}
	ep, err := LoadEnabledPlugins(args[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	g, err := wfcore.NewResolvedGraph(ep)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "ok: %d plugins\n", g.NodeCount())
	return 0
}

func cmdPluginsDiff(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: wf plugins diff FILE_A FILE_B")
		return 2
	}
	ea, err := LoadEnabledPlugins(args[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	eb, err := LoadEnabledPlugins(args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ga, err := wfcore.NewResolvedGraph(ea)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	gb, err := wfcore.NewResolvedGraph(eb)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, line := range diffGraphs(ga, gb) {
		fmt.Fprintln(stdout, line)
	}
	return 0
}

func diffGraphs(a, b *wfcore.ResolvedGraph) []string {
	am := map[string]wfcore.GraphNode{}
	bm := map[string]wfcore.GraphNode{}
	for _, n := range a.Manifest().Nodes {
		am[string(n.ID)] = n
	}
	for _, n := range b.Manifest().Nodes {
		bm[string(n.ID)] = n
	}
	lines := []string{}
	for id, nb := range bm {
		if _, ok := am[id]; !ok {
			lines = append(lines, "added: "+id)
		} else if am[id].Version != nb.Version || strings.Join(am[id].Features, ",") != strings.Join(nb.Features, ",") {
			lines = append(lines, "changed: "+id)
		}
	}
	for id := range am {
		if _, ok := bm[id]; !ok {
			lines = append(lines, "removed: "+id)
		}
	}
	sort.Strings(lines)
	return lines
}
