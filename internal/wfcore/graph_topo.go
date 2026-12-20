package wfcore

import (
	"fmt"
	"sort"
	"strings"
)

// topoSort returns deterministic topo order with layer numbers, or WF1004.
func topoSort(ids []PluginID, metas map[PluginID]PluginMeta) ([]PluginID, map[PluginID]int, error) {
	indeg := map[PluginID]int{}
	adj := map[PluginID][]PluginID{}
	for _, id := range ids {
		indeg[id] = 0
	}
	for _, id := range ids {
		for _, req := range metas[id].Requires {
			indeg[id]++
			adj[req] = append(adj[req], id)
		}
	}
	layers := map[PluginID]int{}
	ready := make([]PluginID, 0)
	for _, id := range ids {
		if indeg[id] == 0 {
			ready = append(ready, id)
		}
	}
	sort.Slice(ready, func(i, j int) bool { return ready[i] < ready[j] })
	order := make([]PluginID, 0, len(ids))
	for len(ready) > 0 {
		cur := ready[0]
		ready = ready[1:]
		order = append(order, cur)
		for _, child := range adj[cur] {
			if layers[cur]+1 > layers[child] {
				layers[child] = layers[cur] + 1
			}
			indeg[child]--
			if indeg[child] == 0 {
				ready = append(ready, child)
			}
		}
		sort.Slice(ready, func(i, j int) bool { return ready[i] < ready[j] })
	}
	if len(order) != len(ids) {
		remaining := map[PluginID]bool{}
		for _, id := range ids {
			if indeg[id] > 0 {
				remaining[id] = true
			}
		}
		return nil, nil, errDependencyCycle(findCycle(remaining, metas))
	}
	return order, layers, nil
}

// findCycle finds one deterministic cycle in the remaining graph.
func findCycle(remaining map[PluginID]bool, metas map[PluginID]PluginMeta) []PluginID {
	ids := make([]PluginID, 0, len(remaining))
	for id := range remaining {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, start := range ids {
		path := []PluginID{}
		pos := map[PluginID]int{}
		cur := start
		for {
			if i, ok := pos[cur]; ok {
				return append(path[i:], cur)
			}
			pos[cur] = len(path)
			path = append(path, cur)
			var next PluginID
			for _, d := range metas[cur].Requires {
				if remaining[d] {
					next = d
					break
				}
			}
			if next == "" {
				break
			}
			cur = next
		}
	}
	return ids // fallback: no simple cycle found
}

func nearestID(target PluginID, candidates []string) string {
	best := ""
	bestD := 1 << 30
	for _, c := range candidates {
		d := levenshtein(string(target), c)
		if d < bestD {
			bestD = d
			best = c
		}
	}
	if bestD <= len(string(target))/2+2 {
		return best
	}
	return ""
}

func levenshtein(a, b string) int {
	rr, cc := []rune(a), []rune(b)
	d := make([][]int, len(rr)+1)
	for i := range d {
		d[i] = make([]int, len(cc)+1)
		d[i][0] = i
	}
	for j := 0; j <= len(cc); j++ {
		d[0][j] = j
	}
	for i := 1; i <= len(rr); i++ {
		for j := 1; j <= len(cc); j++ {
			cost := 1
			if rr[i-1] == cc[j-1] {
				cost = 0
			}
			d[i][j] = min3(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
		}
	}
	return d[len(rr)][len(cc)]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}

func errCapabilityConflictIDs(ids []PluginID, kind PluginKind) *WFError {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
	}
	return newWFErr(WF1003, "capability_conflict",
		fmt.Sprintf("capability conflict: %d %s plugins enabled (%s) with no default",
			len(ids), kind, strings.Join(parts, ", ")),
		"keep one plugin enabled for this kind or mark one Default")
}
