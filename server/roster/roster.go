// Package roster implements the global 6-state session registry and pure
// merge/sort state machine (issue 0812).
package roster

import (
	"sort"
	"sync"
)

// Activity is one of the six canonical session activities.
type Activity string

const (
	ActNeedsInput Activity = "needs_input"
	ActWorking    Activity = "working"
	ActIdle       Activity = "idle"
	ActInactive   Activity = "inactive"
	ActCompleted  Activity = "completed"
	ActFailed     Activity = "failed"
)

// groupRank maps Activity to the strict priority order from issue 0812 AC-1:
// needs_input > working > idle > inactive > completed > failed.
func groupRank(a Activity) int {
	switch a {
	case ActNeedsInput:
		return 6
	case ActWorking:
		return 5
	case ActIdle:
		return 4
	case ActInactive:
		return 3
	case ActCompleted:
		return 2
	case ActFailed:
		return 1
	default:
		return 0
	}
}

// RosterEntry is one top-level session row.
type RosterEntry struct {
	SessionID        string   `json:"sessionId"`
	Title            string   `json:"title,omitempty"`
	Cwd              string   `json:"cwd"`
	IsWorktree       bool     `json:"isWorktree"`
	ModelID          string   `json:"modelId,omitempty"`
	Activity         Activity `json:"activity"`
	LastTurnSummary  string   `json:"lastTurnSummary,omitempty"`
	Resident         bool     `json:"resident"`
	LastChangeUnixMS int64    `json:"lastChangeUnixMs"`
	Pinned           bool     `json:"pinned"`
	Origin           string   `json:"origin"` // "local"
	ParentSessionID  string   `json:"parentSessionId,omitempty"`
	IsSubagent       bool     `json:"isSubagent,omitempty"`
	ContextPercent   int      `json:"contextPercent,omitempty"`
	GitBranch        string   `json:"gitBranch,omitempty"`
	Archived         bool     `json:"archived,omitempty"`
}

// RosterChanged is the incremental delta broadcast on _com.wonderful/roster/changed.
type RosterChanged struct {
	Upserted []RosterEntry `json:"upserted"`
	Removed  []string      `json:"removed"`
}

// DeriveActivity computes the activity from hard evidence with strict
// precedence: needs_input (pending interactions) > working (running turn or
// background jobs/subagents) > terminal (completed/failed) > idle (resident)
// > inactive (disk only).
func DeriveActivity(pendingCount int, turnState string, activeJobs int, resident bool, terminal Activity) Activity {
	if pendingCount > 0 {
		return ActNeedsInput
	}
	if turnState == "running" || activeJobs > 0 {
		return ActWorking
	}
	if terminal == ActCompleted || terminal == ActFailed {
		return terminal
	}
	if resident {
		return ActIdle
	}
	return ActInactive
}

// MergeRoster is a pure function: filters child subagent sessions out of the
// top-level rows, deduplicates by SessionID deterministically and sorts by
// (priority DESC, pinned DESC, lastChangeUnixMS DESC, sessionID ASC).
func MergeRoster(entries []RosterEntry) []RosterEntry {
	byID := map[string]RosterEntry{}
	for _, e := range entries {
		if e.IsSubagent || e.ParentSessionID != "" || e.SessionID == "" {
			continue
		}
		prev, ok := byID[e.SessionID]
		if !ok || e.LastChangeUnixMS > prev.LastChangeUnixMS ||
			(e.LastChangeUnixMS == prev.LastChangeUnixMS && groupRank(e.Activity) > groupRank(prev.Activity)) {
			byID[e.SessionID] = e
		}
	}
	out := make([]RosterEntry, 0, len(byID))
	for _, e := range byID {
		if e.Origin == "" {
			e.Origin = "local"
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := groupRank(out[i].Activity), groupRank(out[j].Activity)
		if ri != rj {
			return ri > rj
		}
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].LastChangeUnixMS != out[j].LastChangeUnixMS {
			return out[i].LastChangeUnixMS > out[j].LastChangeUnixMS
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

// Tracker stores the canonical set of entries and emits diffs on changes.
type Tracker struct {
	mu        sync.Mutex
	entries   map[string]RosterEntry
	OnChanged func(RosterChanged)
}

func NewTracker() *Tracker {
	return &Tracker{entries: map[string]RosterEntry{}}
}

// Apply upserts entries and removes explicit IDs, emitting RosterChanged only
// when something actually changed.
func (t *Tracker) Apply(upserts []RosterEntry, removedIDs ...string) RosterChanged {
	t.mu.Lock()
	var ch RosterChanged
	nowUpserts := map[string]RosterEntry{}
	for _, id := range removedIDs {
		if _, ok := t.entries[id]; ok {
			delete(t.entries, id)
			ch.Removed = append(ch.Removed, id)
		}
	}
	for _, e := range upserts {
		if e.IsSubagent || e.ParentSessionID != "" {
			// Child sessions do not appear as top-level roster rows.
			continue
		}
		if e.Origin == "" {
			e.Origin = "local"
		}
		prev, exists := t.entries[e.SessionID]
		if !exists || !sameEntry(prev, e) {
			nowUpserts[e.SessionID] = e
		}
		t.entries[e.SessionID] = e
	}
	t.mu.Unlock()

	// Build deterministic upsert order via MergeRoster.
	var list []RosterEntry
	for _, e := range nowUpserts {
		list = append(list, e)
	}
	ch.Upserted = MergeRoster(list)
	sort.Strings(ch.Removed)
	if len(ch.Upserted) > 0 || len(ch.Removed) > 0 {
		if t.OnChanged != nil {
			t.OnChanged(ch)
		}
	}
	return ch
}

// Replace swaps the whole known set and emits the minimal diff.
func (t *Tracker) Replace(all []RosterEntry) RosterChanged {
	t.mu.Lock()
	next := map[string]RosterEntry{}
	for _, e := range all {
		if e.IsSubagent || e.ParentSessionID != "" || e.SessionID == "" {
			continue
		}
		if e.Origin == "" {
			e.Origin = "local"
		}
		next[e.SessionID] = e
	}
	var removed []string
	for id := range t.entries {
		if _, ok := next[id]; !ok {
			removed = append(removed, id)
		}
	}
	var upserted []RosterEntry
	for id, e := range next {
		prev, ok := t.entries[id]
		if !ok || !sameEntry(prev, e) {
			upserted = append(upserted, e)
		}
	}
	t.entries = next
	t.mu.Unlock()

	ch := RosterChanged{Upserted: MergeRoster(upserted), Removed: removed}
	sort.Strings(ch.Removed)
	if len(ch.Upserted) > 0 || len(ch.Removed) > 0 {
		if t.OnChanged != nil {
			t.OnChanged(ch)
		}
	}
	return ch
}

func (t *Tracker) Snapshot() []RosterEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]RosterEntry, 0, len(t.entries))
	for _, e := range t.entries {
		out = append(out, e)
	}
	return MergeRoster(out)
}

func (t *Tracker) Get(id string) (RosterEntry, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.entries[id]
	return e, ok
}

func sameEntry(a, b RosterEntry) bool {
	return a.SessionID == b.SessionID && a.Title == b.Title && a.Cwd == b.Cwd &&
		a.Activity == b.Activity && a.Resident == b.Resident &&
		a.LastTurnSummary == b.LastTurnSummary && a.Pinned == b.Pinned &&
		a.LastChangeUnixMS == b.LastChangeUnixMS && a.ModelID == b.ModelID &&
		a.IsWorktree == b.IsWorktree && a.Origin == b.Origin &&
		a.ContextPercent == b.ContextPercent && a.GitBranch == b.GitBranch && a.Archived == b.Archived
}
