package reducer_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
)

func chunkText(text string) string {
	return fmt.Sprintf(`[{"type":"content","content":{"type":"text","text":%q}}]`, text)
}

// TestReducerAppendsStreamingToolOutputAndHandlesErrorCompaction verifies
// streaming tool_call_update append semantics, the 256 KiB per-card cap,
// compaction/error entries and the pure AppendEntryMsg (0834 AC-2).
func TestReducerAppendsStreamingToolOutputAndHandlesErrorCompaction(t *testing.T) {
	st := reducer.NewState()
	st = mustReduce(t, st,
		upd("s1", 1, 1, `{"sessionUpdate":"tool_call","toolCallId":"tc1","title":"run_shell","kind":"execute","rawInput":{"command":"go test"},"status":"in_progress"}`),
		upd("s1", 2, 1, `{"sessionUpdate":"tool_call_update","toolCallId":"tc1","content":`+chunkText("chunk-1|")+`,"_meta":{"com.wonderful/append":true}}`),
		upd("s1", 3, 1, `{"sessionUpdate":"tool_call_update","toolCallId":"tc1","content":`+chunkText("chunk-2|")+`,"_meta":{"com.wonderful/append":true}}`),
		upd("s1", 4, 1, `{"sessionUpdate":"tool_call_update","toolCallId":"tc1","content":`+chunkText("chunk-3")+`,"_meta":{"com.wonderful/append":true}}`),
	)
	e := findToolEntry(t, sessionOf(t, st, "s1"), "tc1")
	if e.RawOutput != "chunk-1|chunk-2|chunk-3" {
		t.Fatalf("streamed RawOutput = %q, want chunk-1|chunk-2|chunk-3", e.RawOutput)
	}
	if e.Title != "run_shell" || e.ToolKind != "execute" || e.ToolStatus != "in_progress" ||
		!strings.Contains(e.RawInput, "go test") {
		t.Fatalf("tool metadata lost during streaming append: %+v", e)
	}
	if len(e.Content) != 3 {
		t.Fatalf("content items = %d, want 3 appended items", len(e.Content))
	}

	// The short `append: true` alias is also accepted.
	st = mustReduce(t, st,
		upd("s1", 5, 1, `{"sessionUpdate":"tool_call","toolCallId":"tc2","title":"tail"}`),
		upd("s1", 6, 1, `{"sessionUpdate":"tool_call_update","toolCallId":"tc2","content":`+chunkText("a")+`,"append":true}`),
		upd("s1", 7, 1, `{"sessionUpdate":"tool_call_update","toolCallId":"tc2","content":`+chunkText("b")+`,"append":true}`),
	)
	if got := findToolEntry(t, sessionOf(t, st, "s1"), "tc2").RawOutput; got != "ab" {
		t.Fatalf("alias append RawOutput = %q, want ab", got)
	}

	// Streaming beyond 256 KiB stays bounded and preserves the tail.
	big := strings.Repeat("x", 100<<10)
	seq := uint64(8)
	for i := 0; i < 4; i++ {
		st = mustReduce(t, st, upd("s1", seq, 1,
			fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"tc1","content":%s,"_meta":{"com.wonderful/append":true}}`,
				chunkText(fmt.Sprintf("MARK%d%s", i, big)))))
		seq++
	}
	bigEntry := findToolEntry(t, sessionOf(t, st, "s1"), "tc1")
	if len(bigEntry.RawOutput) > 256<<10 {
		t.Fatalf("RawOutput length = %d, exceeds 256 KiB cap", len(bigEntry.RawOutput))
	}
	if !strings.HasSuffix(bigEntry.RawOutput, "MARK3"+big) || !strings.Contains(bigEntry.RawOutput, "MARK2") {
		t.Fatal("tail-preserving 256 KiB window did not keep the newest chunks")
	}

	// Compaction and error updates become their own entry kinds.
	st = mustReduce(t, st,
		upd("s1", 100, 1, `{"sessionUpdate":"compaction","summary":"compacted 5 messages","_meta":{"com.wonderful/type":"compaction"}}`),
		upd("s1", 101, 1, `{"sessionUpdate":"error","code":"WF3301","message":"exit 1"}`),
	)
	entries := sessionOf(t, st, "s1").Entries
	var gotCompaction, gotError string
	for _, en := range entries {
		switch en.Kind {
		case reducer.EntryCompaction:
			gotCompaction = en.Text
		case reducer.EntryError:
			gotError = en.Text
		}
	}
	if gotCompaction != "compacted 5 messages" {
		t.Fatalf("compaction entry = %q, want compacted 5 messages", gotCompaction)
	}
	if gotError != "WF3301: exit 1" {
		t.Fatalf("error entry = %q, want WF3301: exit 1", gotError)
	}

	// AppendEntryMsg (used by op feedback) stays pure and appends a new entry.
	before, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := reducer.Reduce(st, reducer.AppendEntryMsg{
		SessionID: "s1", Kind: reducer.EntryNotice, Text: "model set to fast",
	})
	after, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("AppendEntryMsg mutated its input state")
	}
	last := sessionOf(t, next, "s1").Entries[len(sessionOf(t, next, "s1").Entries)-1]
	if last.Kind != reducer.EntryNotice || last.Text != "model set to fast" {
		t.Fatalf("appended entry = %+v", last)
	}
}
