package transcript_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/transcript"
)

func TestAskUserToolOutputSummarizesAnswers(t *testing.T) {
	sm := &reducer.SessionModel{
		SessionID: "s1",
		Entries: []reducer.Entry{{
			ID: "tc-ask", Kind: reducer.EntryToolCall, ToolCallID: "tc-ask",
			Title: "ask_user", ToolKind: "other", ToolStatus: "completed",
			RawInput:  `{"questions":[{"id":"q1","question":"选择部署环境？"}]}`,
			RawOutput: `{"answers":[{"id":"q1","selected":["预发环境 staging"]}],"outcome":"answered"}`,
		}},
	}
	const width = 60
	lines := transcript.LayoutTranscript(sm, width, nil)
	joined := make([]string, len(lines))
	for i, l := range lines {
		joined[i] = l.Text
		if textutil.Width(l.Text) > width {
			t.Fatalf("line %d exceeds width %d: %q", i, width, l.Text)
		}
	}
	all := strings.Join(joined, "\n")
	if strings.Contains(all, `"answers"`) || !strings.Contains(all, "选择部署环境？ → 预发环境 staging") {
		t.Fatalf("ask_user output not summarized cleanly:\n%s", all)
	}
	// Full layout and windowed viewport must agree on line counts for heights.
	res := transcript.RenderViewportLines(sm, width, 2, 0, transcript.NewRenderCache())
	if len(res.Lines) != 2 || res.Total != len(lines) {
		t.Fatalf("viewport height mismatch: got %d lines total=%d, want total=%d", len(res.Lines), res.Total, len(lines))
	}
}
