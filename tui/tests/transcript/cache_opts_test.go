package transcript_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/transcript"
)

func TestRenderCacheOptionHeightsMatchLayout(t *testing.T) {
	sm := &reducer.SessionModel{
		SessionID: "s-cache-opts",
		Entries: []reducer.Entry{
			{ID: "u1", Kind: reducer.EntryUser, Text: "hello world"},
			{ID: "th1", Kind: reducer.EntryThinking, Text: strings.Repeat("reasoning detail ", 30), Expanded: true},
			{ID: "t1", Kind: reducer.EntryToolCall, Title: "run_shell", ToolKind: "execute",
				RawOutput: "out01\nout02\nout03\nout04\nout05\nout06\nout07\nout08\nout09\nout10\nout11\nout12\nout13\nout14\nout15", Expanded: false},
			{ID: "a1", Kind: reducer.EntryAssistantText, Text: "answer"},
		},
	}
	c := transcript.NewRenderCache()
	c.BlockGap = 0
	c.HideThinking = true
	c.ToolExpanded = func(_ *reducer.SessionModel, i int) bool {
		return sm.Entries[i].Kind == reducer.EntryToolCall
	}
	c.ThinkingMaxWidth = 60

	lines := transcript.LayoutTranscript(sm, 100, c)
	est := transcript.EstimateTotalHeight(sm, 100, c)
	if len(lines) != est {
		t.Fatalf("LayoutTranscript len=%d != EstimateTotalHeight=%d", len(lines), est)
	}
	// Thinking collapsed to 1 line; tool expanded shows all 20 output lines.
	joined := make([]string, len(lines))
	for i, l := range lines {
		joined[i] = l.Text
	}
	joinedStr := strings.Join(joined, "\n")
	if strings.Contains(joinedStr, "reasoning detail") {
		t.Fatal("HideThinking leaked thinking body text")
	}
	if !strings.Contains(joinedStr, "out15") {
		t.Fatal("ToolExpanded did not expand tool output")
	}
}
