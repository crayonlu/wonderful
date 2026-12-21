package wftestkit_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// transcript renders a session record whose ids, timestamps and duration vary
// between runs.
func transcript(t *testing.T, sessionID string, created time.Time, durationMS int) []byte {
	t.Helper()
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"schema":"wf.session.v1","session_id":%q,"created_at":%q}`+"\n", sessionID, created.Format(time.RFC3339))
	for _, ev := range []wfcore.AgentEvent{
		wfcore.StepStarted{Gen: 1},
		wfcore.TextDelta{Gen: 1, Text: "hello"},
		wfcore.ToolStarted{ID: "t1"},
		wfcore.ToolFinished{ID: "t1", OK: true},
		wfcore.AgentTurnFinished{Gen: 1, Reason: wfcore.ExitReason{Kind: wfcore.ExitStop}},
	} {
		line, err := wfcore.MarshalAgentEvent(ev)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, `{"schema":"wf.session.v1","duration_ms":%d,"session_id":%q}`+"\n", durationMS, sessionID)
	return b.Bytes()
}

// AC-0901-6: replay fixtures compare byte-for-byte after normalization, and
// normalization removes exactly the volatile fields.
func TestReplayFixtureIsByteEqual(t *testing.T) {
	r := wftestkit.Replay{Dir: "../testdata/replays"}
	a := wftestkit.Normalize(transcript(t, "11111111-1111-1111-1111-111111111111", time.Date(2026, 12, 21, 1, 2, 3, 0, time.UTC), 12))
	b := wftestkit.Normalize(transcript(t, "22222222-2222-2222-2222-222222222222", time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), 9999))
	if !bytes.Equal(a, b) {
		t.Fatalf("normalization is not stable:\n%s\n---\n%s", a, b)
	}
	r.Compare(t, "basic/session.ndjson", a)
}

// A temp path in the transcript must not make the golden machine-specific.
func TestReplayNormalizesTempPaths(t *testing.T) {
	in := []byte(`{"full_output":"/var/folders/ab/T/wf-spill-1234.txt","session_id":"x","created_at":"2026-12-21T00:00:00Z","duration_ms":7}`)
	got := string(wftestkit.Normalize(in))
	for _, bad := range []string{"/var/folders", `"x"`, "2026-12-21T", ":7"} {
		if bytes.Contains([]byte(got), []byte(bad)) {
			t.Fatalf("normalized output still contains %q: %s", bad, got)
		}
	}
	for _, want := range []string{"<path>", "<id>", "<ts>", "<ms>"} {
		if !bytes.Contains([]byte(got), []byte(want)) {
			t.Fatalf("missing placeholder %q in %s", want, got)
		}
	}
}
