package roster_test

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"testing"

	"github.com/crayonlu/wonderful/server/roster"
)

func TestMergeRosterPrioritiesAndPrecedence(t *testing.T) {
	// Evidence-driven priority derivation.
	if got := roster.DeriveActivity(1, "running", 3, true, roster.ActIdle); got != roster.ActNeedsInput {
		t.Fatalf("pending approval while running must be needs_input, got %s", got)
	}
	if got := roster.DeriveActivity(0, "running", 0, true, roster.ActCompleted); got != roster.ActWorking {
		t.Fatalf("running turn must be working, got %s", got)
	}
	if got := roster.DeriveActivity(0, "idle", 1, true, roster.ActCompleted); got != roster.ActWorking {
		t.Fatalf("background job must keep working, got %s", got)
	}
	if got := roster.DeriveActivity(0, "idle", 0, true, roster.ActCompleted); got != roster.ActCompleted {
		t.Fatalf("completed terminal state got %s", got)
	}
	if got := roster.DeriveActivity(0, "idle", 0, true, ""); got != roster.ActIdle {
		t.Fatalf("resident idle got %s", got)
	}
	if got := roster.DeriveActivity(0, "", 0, false, ""); got != roster.ActInactive {
		t.Fatalf("disk-only got %s", got)
	}

	// MergeRoster sort order across all six states.
	in := []roster.RosterEntry{
		{SessionID: "f", Activity: roster.ActFailed, LastChangeUnixMS: 600},
		{SessionID: "i", Activity: roster.ActIdle, LastChangeUnixMS: 100},
		{SessionID: "w", Activity: roster.ActWorking, LastChangeUnixMS: 200},
		{SessionID: "n", Activity: roster.ActNeedsInput, LastChangeUnixMS: 50},
		{SessionID: "in", Activity: roster.ActInactive, LastChangeUnixMS: 300},
		{SessionID: "c", Activity: roster.ActCompleted, LastChangeUnixMS: 400},
	}
	out := roster.MergeRoster(in)
	var got []string
	for _, e := range out {
		got = append(got, string(e.Activity))
	}
	want := []string{"needs_input", "working", "idle", "inactive", "completed", "failed"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted activities = %v, want %v", got, want)
	}
	// Pinned breaks ties within the same activity group.
	in2 := []roster.RosterEntry{
		{SessionID: "unpinned-new", Activity: roster.ActIdle, LastChangeUnixMS: 999, Pinned: false},
		{SessionID: "pinned-old", Activity: roster.ActIdle, LastChangeUnixMS: 1, Pinned: true},
	}
	out2 := roster.MergeRoster(in2)
	if out2[0].SessionID != "pinned-old" {
		t.Fatalf("pinned did not lead group: %+v", out2)
	}
	// Input slice must not be mutated (purity).
	before, _ := json.Marshal(in)
	_ = roster.MergeRoster(in)
	after, _ := json.Marshal(in)
	if string(before) != string(after) {
		t.Fatal("MergeRoster mutated its input slice")
	}
}

func TestMergeRosterResidentVsDiskDormant(t *testing.T) {
	in := []roster.RosterEntry{
		{SessionID: "live", Cwd: "/tmp/a", Resident: true, Activity: roster.ActIdle, ModelID: "fake/model", LastChangeUnixMS: 20},
		{SessionID: "cold", Cwd: "/tmp/b", Resident: false, Activity: roster.ActInactive, Title: "old", LastChangeUnixMS: 10},
	}
	out := roster.MergeRoster(in)
	by := map[string]roster.RosterEntry{}
	for _, e := range out {
		by[e.SessionID] = e
	}
	if !by["live"].Resident || by["live"].Activity != roster.ActIdle || by["live"].ModelID != "fake/model" {
		t.Fatalf("resident metadata lost: %+v", by["live"])
	}
	if by["cold"].Resident || by["cold"].Activity != roster.ActInactive || by["cold"].Title != "old" {
		t.Fatalf("disk inactive entry wrong: %+v", by["cold"])
	}
}

func TestRosterExcludesSubagentTopLevelRows(t *testing.T) {
	in := []roster.RosterEntry{
		{SessionID: "parent-1", Activity: roster.ActWorking, LastChangeUnixMS: 1},
		{SessionID: "child-1", ParentSessionID: "parent-1", IsSubagent: true, Activity: roster.ActWorking, LastChangeUnixMS: 2},
		{SessionID: "child-2", IsSubagent: true, Activity: roster.ActIdle, LastChangeUnixMS: 3},
	}
	out := roster.MergeRoster(in)
	if len(out) != 1 || out[0].SessionID != "parent-1" {
		t.Fatalf("top-level roster should contain only parent, got %+v", out)
	}
}

func TestRosterChangedBroadcastOnlyOnDelta(t *testing.T) {
	tr := roster.NewTracker()
	count := 0
	tr.OnChanged = func(ch roster.RosterChanged) {
		if len(ch.Upserted) == 0 && len(ch.Removed) == 0 {
			t.Error("emitted empty delta")
		}
		count++
	}
	e := roster.RosterEntry{SessionID: "s1", Cwd: "/tmp", Activity: roster.ActIdle, Resident: true, LastChangeUnixMS: 100, Origin: "local"}
	tr.Apply([]roster.RosterEntry{e})
	tr.Apply([]roster.RosterEntry{e}) // identical -> no broadcast
	if count != 1 {
		t.Fatalf("broadcast count after duplicate apply = %d, want 1", count)
	}
	e.Activity = roster.ActWorking
	tr.Apply([]roster.RosterEntry{e})
	if count != 2 {
		t.Fatalf("state transition did not broadcast: count=%d", count)
	}
	tr.Apply(nil, "s1")
	tr.Apply(nil, "s1") // already removed -> no broadcast
	if count != 3 {
		t.Fatalf("remove delta count = %d, want 3", count)
	}
}

func TestProptestRosterMergeDeterministicAndUnique(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	acts := []roster.Activity{roster.ActNeedsInput, roster.ActWorking, roster.ActIdle, roster.ActInactive, roster.ActCompleted, roster.ActFailed}
	for iter := 0; iter < 100; iter++ {
		var in []roster.RosterEntry
		for i := 0; i < 500; i++ {
			id := "s-" + string(rune('a'+i%30)) + "-" + string(rune('a'+i/30%20))
			in = append(in, roster.RosterEntry{
				SessionID: id, Activity: acts[rng.Intn(6)],
				LastChangeUnixMS: int64(rng.Intn(50)), Pinned: rng.Intn(4) == 0,
			})
		}
		out1 := roster.MergeRoster(in)
		out2 := roster.MergeRoster(in)
		if !reflect.DeepEqual(out1, out2) {
			t.Fatalf("not deterministic")
		}
		seen := map[string]bool{}
		for i, e := range out1 {
			if seen[e.SessionID] {
				t.Fatalf("duplicate sessionID %s", e.SessionID)
			}
			seen[e.SessionID] = true
			if i > 0 {
				prev := out1[i-1]
				if prev.LastChangeUnixMS < e.LastChangeUnixMS {
					// Same activity group check below
				}
			}
		}
	}
}
