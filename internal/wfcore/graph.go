package wfcore

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// EnabledPlugins is the [plugins] section input to the resolver (issue 0002 will
// add config parsing/validation around it).
type EnabledPlugins struct {
	Preset  string
	Enable  []PluginID
	Disable []PluginID
}

// GraphNode is one frozen node in a ResolvedGraph manifest.
type GraphNode struct {
	ID               PluginID   `json:"id"`
	Version          string     `json:"version"`
	Kind             PluginKind `json:"kind"`
	Requires         []PluginID `json:"requires"`
	RequiresOptional []PluginID `json:"requires_optional,omitempty"`
	Features         []string   `json:"features"`
	Layer            int        `json:"layer"`
	Default          bool       `json:"default,omitempty"`
}

// GraphEdge is a dependency edge in the manifest (from dependency to dependent).
type GraphEdge struct {
	From PluginID `json:"from"`
	To   PluginID `json:"to"`
}

// GraphManifest is the frozen, JSON-serialisable description of a resolved graph.
// Same binary + same EnabledPlugins => byte-identical manifest (D7.2).
type GraphManifest struct {
	Schema          string      `json:"schema"`
	ABI             uint32      `json:"abi"`
	Preset          string      `json:"preset,omitempty"`
	Nodes           []GraphNode `json:"nodes"`
	Edges           []GraphEdge `json:"edges"`
	MissingOptional []PluginID  `json:"missing_optional"`
}

// ResolvedGraph is an immutable, goroutine-safe resolved plugin graph.
type ResolvedGraph struct {
	manifest GraphManifest
	metas    map[PluginID]PluginMeta
	regs     map[PluginID]PluginRegistration
	order    []PluginID // topo order, layer then id
	layers   map[PluginID]int
}

// NodeCount reports the number of nodes in the graph.
func (g *ResolvedGraph) NodeCount() int { return len(g.order) }

// Order returns the topo-sorted plugin ids (layer, then id).
func (g *ResolvedGraph) Order() []PluginID { return append([]PluginID(nil), g.order...) }

// Manifest returns a deep copy of the frozen manifest. Callers may not mutate
// the graph through the returned value (slices are copied).
func (g *ResolvedGraph) Manifest() GraphManifest { return cloneManifest(g.manifest) }

// ManifestJSON is the canonical byte representation used by `wf plugins graph --json`.
func (g *ResolvedGraph) ManifestJSON() ([]byte, error) { return json.Marshal(g.manifest) }

func cloneManifest(m GraphManifest) GraphManifest {
	out := m
	out.Nodes = make([]GraphNode, len(m.Nodes))
	for i, n := range m.Nodes {
		n.Requires = append([]PluginID{}, n.Requires...)
		n.RequiresOptional = append([]PluginID{}, n.RequiresOptional...)
		n.Features = append([]string{}, n.Features...)
		out.Nodes[i] = n
	}
	out.Edges = append([]GraphEdge{}, m.Edges...)
	out.MissingOptional = append([]PluginID{}, m.MissingOptional...)
	return out
}

func (g *ResolvedGraph) meta(id PluginID) (PluginMeta, bool) {
	m, ok := g.metas[id]
	return m, ok
}

// NewResolvedGraph resolves the enabled set into a frozen, deterministic graph.
// It is pure: no file system, no clock, no randomness.
func NewResolvedGraph(cfg *EnabledPlugins) (*ResolvedGraph, error) {
	if cfg == nil {
		cfg = &EnabledPlugins{}
	}

	enabled := map[PluginID]bool{}
	if cfg.Preset != "" {
		ids, ok := presetPlugins(cfg.Preset)
		if !ok {
			return nil, newWFErr(WF1001, "unknown_preset",
				fmt.Sprintf("preset %q is not in the compiled preset table", cfg.Preset),
				"available presets: "+strings.Join(PresetNames(), ", "))
		}
		for _, id := range ids {
			enabled[id] = true
		}
	}
	for _, id := range cfg.Enable {
		enabled[id] = true
	}
	for _, id := range cfg.Disable {
		if id == CoreRegistryID || id == CoreControlID {
			continue // kernel is not disableable
		}
		delete(enabled, id)
	}
	// core.registry is always present: it is the kernel itself.
	if _, ok := lookupRegistration(CoreRegistryID); ok {
		enabled[CoreRegistryID] = true
	}

	metas := map[PluginID]PluginMeta{}
	regs := map[PluginID]PluginRegistration{}
	ids := sortedIDs(enabled)
	snap := registrySnapshot()

	// 1) existence + ABI.
	for _, id := range ids {
		reg, ok := snap[id]
		if !ok {
			if knownCatalog(id) {
				return nil, errUnavailablePlugin(id, "not built into this binary")
			}
			return nil, errUnknownPlugin(id, nearestID(id, allKnownIDs()))
		}
		m := reg.Meta()
		if m.ABI != PluginABI {
			return nil, errABIMismatch(id, m.ABI, PluginABI)
		}
		metas[id] = m
		regs[id] = reg
	}

	// 2) dependencies (required hard; optional recorded).
	missingOptional := make([]PluginID, 0)
	for _, id := range ids {
		m := metas[id]
		for _, req := range m.Requires {
			if !enabled[req] {
				return nil, errMissingDependency(id, req)
			}
		}
		for _, opt := range m.RequiresOptional {
			if !enabled[opt] {
				missingOptional = append(missingOptional, opt)
			}
		}
	}
	sort.Slice(missingOptional, func(i, j int) bool { return missingOptional[i] < missingOptional[j] })

	// 3) capability conflict: at most one enabled plugin per non-kernel kind unless one is Default.
	byKind := map[PluginKind][]PluginID{}
	for _, id := range ids {
		k := metas[id].Kind
		if k == KindKernel {
			continue
		}
		byKind[k] = append(byKind[k], id)
	}
	for _, k := range sortedKinds(byKind) {
		group := byKind[k]
		if k == KindTool {
			continue // a tool registry aggregates many tools
		}
		if len(group) < 2 {
			continue
		}
		defaults := 0
		for _, id := range group {
			if metas[id].Default {
				defaults++
			}
		}
		if defaults != 1 {
			return nil, errCapabilityConflictIDs(group, k)
		}
	}

	// 4) topo sort (Kahn, ties by id); mismatch => cycle WF1004.
	order, layers, err := topoSort(ids, metas)
	if err != nil {
		return nil, err
	}

	// 5) freeze the manifest.
	nodes := make([]GraphNode, 0, len(order))
	for _, id := range order {
		m := metas[id]
		nodes = append(nodes, GraphNode{
			ID:               id,
			Version:          m.Version,
			Kind:             m.Kind,
			Requires:         sortedCopy(m.Requires),
			RequiresOptional: sortedCopy(m.RequiresOptional),
			Features:         m.Features.Names(),
			Layer:            layers[id],
			Default:          m.Default,
		})
	}
	edges := make([]GraphEdge, 0)
	for _, id := range order {
		m := metas[id]
		for _, req := range m.Requires {
			edges = append(edges, GraphEdge{From: req, To: id})
		}
		for _, opt := range m.RequiresOptional {
			if enabled[opt] {
				edges = append(edges, GraphEdge{From: opt, To: id})
			}
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From == edges[j].From {
			return edges[i].To < edges[j].To
		}
		return edges[i].From < edges[j].From
	})

	manifest := GraphManifest{
		Schema:          "wf.plugins.v1",
		ABI:             PluginABI,
		Preset:          cfg.Preset,
		Nodes:           nodes,
		Edges:           edges,
		MissingOptional: missingOptional,
	}

	return &ResolvedGraph{manifest: manifest, metas: metas, regs: regs, order: order, layers: layers}, nil
}

func sortedIDs(m map[PluginID]bool) []PluginID {
	ids := make([]PluginID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedCopy(ids []PluginID) []PluginID {
	out := append([]PluginID{}, ids...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sortedKinds(m map[PluginKind][]PluginID) []PluginKind {
	out := make([]PluginKind, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func allKnownIDs() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, r := range Registered() {
		id := string(r.Meta().ID)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for name := range presetTable {
		for _, id := range presetTable[name] {
			if !seen[string(id)] {
				seen[string(id)] = true
				out = append(out, string(id))
			}
		}
	}
	sort.Strings(out)
	return out
}
