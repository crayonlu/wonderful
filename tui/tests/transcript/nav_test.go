package transcript_test

import (
	"slices"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/transcript"
)

func TestTranscriptTurnStartsAndJump(t *testing.T) {
	sm := &reducer.SessionModel{
		SessionID: "turn-nav",
		Entries: []reducer.Entry{
			{ID: "u1", Kind: reducer.EntryUser, Text: "first question"},
			{ID: "a1", Kind: reducer.EntryAssistantText, Text: "answer one"},
			{ID: "t1", Kind: reducer.EntryToolCall, ToolCallID: "tc1", Title: "edit main.go",
				ToolStatus: "completed", RawOutput: "out1\nout2\nout3"},
			{ID: "u2", Kind: reducer.EntryUser, Text: "second question"},
			{ID: "a2", Kind: reducer.EntryAssistantText, Text: "answer two\nmore"},
			{ID: "u3", Kind: reducer.EntryUser, Text: "third question"},
			{ID: "a3", Kind: reducer.EntryAssistantText, Text: "answer three"},
		},
	}
	cache := transcript.NewRenderCache()
	lines := transcript.LayoutTranscript(sm, 80, cache)
	if got, want := len(lines), 11; got != want {
		t.Fatalf("laid-out lines = %d, want %d", got, want)
	}
	starts := transcript.TurnStarts(sm, 80, cache)
	want := []int{0, 6, 9}
	if !slices.Equal(starts, want) {
		t.Fatalf("TurnStarts = %v, want %v", starts, want)
	}
	for _, s := range starts {
		if lines[s].Kind != reducer.EntryUser {
			t.Fatalf("line %d = %q (%s), want EntryUser", s, lines[s].Text, lines[s].Kind)
		}
	}

	maxTop := 10
	cases := []struct {
		name     string
		top, dir int
		want     int
	}{
		{"prev from bottom", 10, -1, 9},
		{"prev to second", 9, -1, 6},
		{"prev to first", 6, -1, 0},
		{"prev clamps at top", 0, -1, 0},
		{"prev from mid", 5, -1, 0},
		{"next to second", 0, +1, 6},
		{"next to third", 6, +1, 9},
		{"next clamps at bottom", 9, +1, maxTop},
		{"next from mid", 5, +1, 6},
	}
	for _, tc := range cases {
		if got := transcript.JumpTurnTop(starts, tc.top, tc.dir, maxTop); got != tc.want {
			t.Fatalf("%s: JumpTurnTop(%v, %d, %d, %d) = %d, want %d",
				tc.name, starts, tc.top, tc.dir, maxTop, got, tc.want)
		}
	}
	if got := transcript.JumpTurnTop(nil, 5, -1, maxTop); got != 0 {
		t.Fatalf("JumpTurnTop(nil, -, -1) = %d, want 0", got)
	}
	if got := transcript.JumpTurnTop(nil, 5, +1, maxTop); got != maxTop {
		t.Fatalf("JumpTurnTop(nil, -, +1) = %d, want %d", got, maxTop)
	}
}
