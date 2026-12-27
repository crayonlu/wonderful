package wire_test

import (
	"encoding/json"
	"testing"

	"github.com/crayonlu/wonderful/server/roster"
)

func TestRosterEntrySchemaAllowsContextPercentAndGitBranch(t *testing.T) {
	c := loadCompilers(t)
	sch := mustCompile(t, c, "roster-entry.schema.json")

	// Legacy fields remain valid and the optional telemetry fields are omitted.
	legacy, err := json.Marshal(roster.RosterEntry{
		SessionID: "s1", Cwd: "/tmp", Activity: roster.ActIdle, Resident: true,
		IsWorktree: false, LastChangeUnixMS: 1700000000000, Origin: "local",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(mustDecode(t, legacy)); err != nil {
		t.Fatalf("legacy roster entry rejected: %v", err)
	}
	var legacyMap map[string]any
	if err := json.Unmarshal(legacy, &legacyMap); err != nil {
		t.Fatal(err)
	}
	if _, ok := legacyMap["contextPercent"]; ok {
		t.Fatal("legacy entry unexpectedly emitted contextPercent")
	}
	if _, ok := legacyMap["gitBranch"]; ok {
		t.Fatal("legacy entry unexpectedly emitted gitBranch")
	}

	// New telemetry fields validate alongside all legacy fields.
	telemetry, err := json.Marshal(roster.RosterEntry{
		SessionID: "s2", Title: "demo", Cwd: "/repo", ModelID: "fake/model",
		Activity: roster.ActWorking, Resident: true, LastChangeUnixMS: 1700000000001,
		Origin: "local", ContextPercent: 85, GitBranch: "feature/telemetry",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(mustDecode(t, telemetry)); err != nil {
		t.Fatalf("telemetry roster entry rejected: %v", err)
	}
	var telemetryMap map[string]any
	if err := json.Unmarshal(telemetry, &telemetryMap); err != nil {
		t.Fatal(err)
	}
	if telemetryMap["contextPercent"] != float64(85) || telemetryMap["gitBranch"] != "feature/telemetry" {
		t.Fatalf("telemetry fields lost on marshal: %v", telemetryMap)
	}

	// Range and type constraints are enforced by the schema.
	for _, bad := range []string{
		`{"sessionId":"s3","cwd":"/tmp","activity":"idle","resident":true,"isWorktree":false,"lastChangeUnixMs":1,"origin":"local","contextPercent":-1}`,
		`{"sessionId":"s3","cwd":"/tmp","activity":"idle","resident":true,"isWorktree":false,"lastChangeUnixMs":1,"origin":"local","contextPercent":101}`,
		`{"sessionId":"s3","cwd":"/tmp","activity":"idle","resident":true,"isWorktree":false,"lastChangeUnixMs":1,"origin":"local","contextPercent":12.5}`,
		`{"sessionId":"s3","cwd":"/tmp","activity":"idle","resident":true,"isWorktree":false,"lastChangeUnixMs":1,"origin":"local","gitBranch":42}`,
	} {
		if err := sch.Validate(mustDecode(t, json.RawMessage(bad))); err == nil {
			t.Errorf("schema accepted invalid entry: %s", bad)
		}
	}
}
