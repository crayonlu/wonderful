// Package dashboard implements the pure Agent Dashboard row builder and view
// (issue 0822) plus the Esc-ladder / row-action interaction state machine
// (issue 0823).
package dashboard

import (
	"fmt"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/tui/reducer"
)

// Grouping selects how non-pinned sessions are grouped.
type Grouping int

const (
	GroupByState Grouping = iota
	GroupByDir
)

// DashboardViewOptions are the pure inputs that shape dashboard rows.
type DashboardViewOptions struct {
	Grouping        Grouping
	Filter          string
	SearchActive    bool
	CollapsedGroups map[string]bool
	ExpandedMore    map[string]bool
	PinnedIDs       []string
	SelectedIndex   int
	PreviewEnabled  bool
}

// RowKind discriminates dashboard rows.
type RowKind int

const (
	RowSectionHeader RowKind = iota
	RowEntry
	RowMore
)

// Row is one dashboard list line.
type Row struct {
	Kind      RowKind
	Group     string
	Label     string
	Count     int
	SessionID string
	Entry     reducer.RosterRow
}

var stateOrder = []string{"needs_input", "working", "idle", "inactive", "completed", "failed"}

// activityRank returns the 6-state priority (higher is more urgent).
func activityRank(a string) int {
	switch a {
	case "needs_input":
		return 6
	case "working":
		return 5
	case "idle":
		return 4
	case "inactive":
		return 3
	case "completed":
		return 2
	case "failed":
		return 1
	}
	return 0
}

func matchesFilter(r reducer.RosterRow, filter string) bool {
	f := strings.ToLower(strings.TrimSpace(filter))
	if f == "" {
		return true
	}
	if strings.HasPrefix(f, "state:") {
		return strings.ToLower(r.Activity) == strings.TrimPrefix(f, "state:")
	}
	// Grok Build search prefix: s:<state> (e.g. s:working, s:idle).
	if strings.HasPrefix(f, "s:") {
		st := strings.TrimPrefix(f, "s:")
		switch st {
		case "busy", "running":
			st = "working"
		case "done":
			st = "idle"
		}
		return strings.ToLower(r.Activity) == st
	}
	hay := strings.ToLower(r.Title + "\n" + r.Cwd + "\n" + r.LastTurnSummary + "\n" + r.SessionID)
	return strings.Contains(hay, f)
}

// BuildDashboardRows computes the ordered visible rows for a roster.
func BuildDashboardRows(roster []reducer.RosterRow, opts DashboardViewOptions, nowMS int64) []Row {
	filtering := strings.TrimSpace(opts.Filter) != ""
	var valid []reducer.RosterRow
	for _, r := range roster {
		if r.SessionID == "" || r.IsSubagent || r.ParentSessionID != "" || r.Archived {
			continue
		}
		if filtering && !matchesFilter(r, opts.Filter) {
			continue
		}
		valid = append(valid, r)
	}

	pinID := map[string]bool{}
	for _, id := range opts.PinnedIDs {
		pinID[id] = true
	}
	var pinned, rest []reducer.RosterRow
	for _, r := range valid {
		if r.Pinned || pinID[r.SessionID] {
			pinned = append(pinned, r)
		} else {
			rest = append(rest, r)
		}
	}
	orderIndex := map[string]int{}
	for i, id := range opts.PinnedIDs {
		orderIndex[id] = i
	}
	sort.SliceStable(pinned, func(i, j int) bool {
		oi, iok := orderIndex[pinned[i].SessionID]
		oj, jok := orderIndex[pinned[j].SessionID]
		if iok && jok {
			return oi < oj
		}
		if iok != jok {
			return iok
		}
		if pinned[i].LastChangeUnixMS != pinned[j].LastChangeUnixMS {
			return pinned[i].LastChangeUnixMS > pinned[j].LastChangeUnixMS
		}
		return pinned[i].SessionID < pinned[j].SessionID
	})

	var out []Row
	if len(pinned) > 0 {
		out = append(out, Row{Kind: RowSectionHeader, Group: "pinned", Label: "pinned", Count: len(pinned)})
		for _, r := range pinned {
			out = append(out, Row{Kind: RowEntry, Group: "pinned", SessionID: r.SessionID, Entry: r})
		}
	}
	if opts.Grouping == GroupByDir {
		return append(out, dirGroups(rest, opts)...)
	}
	return append(out, stateGroups(rest, opts, nowMS, filtering)...)
}

func stateGroups(rest []reducer.RosterRow, opts DashboardViewOptions, nowMS int64, filtering bool) []Row {
	byState := map[string][]reducer.RosterRow{}
	for _, r := range rest {
		byState[r.Activity] = append(byState[r.Activity], r)
	}
	var out []Row
	for _, g := range stateOrder {
		entries := byState[g]
		if len(entries) == 0 {
			continue
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].LastChangeUnixMS != entries[j].LastChangeUnixMS {
				return entries[i].LastChangeUnixMS > entries[j].LastChangeUnixMS
			}
			return entries[i].SessionID < entries[j].SessionID
		})
		total := len(entries)
		out = append(out, Row{Kind: RowSectionHeader, Group: g, Label: g, Count: total})
		if !filtering && g == "inactive" && collapsed(opts, "inactive", true) {
			continue
		}
		if !filtering && g == "idle" && !opts.ExpandedMore["idle"] {
			visible := idleVisible(entries, nowMS)
			for _, r := range visible {
				out = append(out, Row{Kind: RowEntry, Group: g, SessionID: r.SessionID, Entry: r})
			}
			if hidden := total - len(visible); hidden > 0 {
				out = append(out, Row{Kind: RowMore, Group: g, Label: fmt.Sprintf("%d more", hidden), Count: hidden})
			}
			continue
		}
		for _, r := range entries {
			out = append(out, Row{Kind: RowEntry, Group: g, SessionID: r.SessionID, Entry: r})
		}
	}
	return out
}

func dirGroups(rest []reducer.RosterRow, opts DashboardViewOptions) []Row {
	byDir := map[string][]reducer.RosterRow{}
	for _, r := range rest {
		key := r.Cwd
		if key == "" {
			key = "(no cwd)"
		}
		byDir[key] = append(byDir[key], r)
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var out []Row
	for _, d := range dirs {
		entries := byDir[d]
		sort.SliceStable(entries, func(i, j int) bool {
			ri, rj := activityRank(entries[i].Activity), activityRank(entries[j].Activity)
			if ri != rj {
				return ri > rj
			}
			if entries[i].LastChangeUnixMS != entries[j].LastChangeUnixMS {
				return entries[i].LastChangeUnixMS > entries[j].LastChangeUnixMS
			}
			return entries[i].SessionID < entries[j].SessionID
		})
		out = append(out, Row{Kind: RowSectionHeader, Group: d, Label: d, Count: len(entries)})
		for _, r := range entries {
			out = append(out, Row{Kind: RowEntry, Group: d, SessionID: r.SessionID, Entry: r})
		}
	}
	return out
}

func collapsed(opts DashboardViewOptions, group string, def bool) bool {
	if opts.CollapsedGroups != nil {
		if v, ok := opts.CollapsedGroups[group]; ok {
			return v
		}
	}
	return def
}

const hourMS = int64(3600_000)

// idleVisible keeps the newest 8 idle sessions plus any active within 1 hour.
func idleVisible(entries []reducer.RosterRow, nowMS int64) []reducer.RosterRow {
	keep := map[int]bool{}
	for i := 0; i < len(entries) && i < 8; i++ {
		keep[i] = true
	}
	for i, e := range entries {
		if nowMS-e.LastChangeUnixMS <= hourMS {
			keep[i] = true
		}
	}
	out := make([]reducer.RosterRow, 0, len(entries))
	for i, e := range entries {
		if keep[i] {
			out = append(out, e)
		}
	}
	return out
}
