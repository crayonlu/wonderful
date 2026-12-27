package transcript_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

func joinLines(lines []transcript.Line) string {
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = l.Text
	}
	return strings.Join(parts, "\n")
}

func mixedSession(n int) *reducer.SessionModel {
	sm := &reducer.SessionModel{SessionID: "s1", FollowTail: true}
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("u%d", i), Kind: reducer.EntryUser, Text: fmt.Sprintf("question %d", i)})
		case 1:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("a%d", i), Kind: reducer.EntryAssistantText, Text: fmt.Sprintf("answer %d", i)})
		case 2:
			sm.Entries = append(sm.Entries, reducer.Entry{
				ID: fmt.Sprintf("t%d", i), Kind: reducer.EntryToolCall, ToolCallID: fmt.Sprintf("tc%d", i),
				Title: fmt.Sprintf("tool %d", i), ToolKind: "edit", ToolStatus: "completed",
				RawOutput: "ok line 1\nok line 2",
			})
		default:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("k%d", i), Kind: reducer.EntryThinking, Text: "pondering"})
		}
	}
	return sm
}

func TestTranscriptPrefixStabilityOnAppend(t *testing.T) {
	cache := transcript.NewRenderCache()
	sm := mixedSession(20)
	l1 := transcript.LayoutTranscript(sm, 80, cache)
	if len(l1) == 0 {
		t.Fatal("no lines rendered")
	}
	callsAfterFirst := cache.LayoutCalls

	// Append 20 new entries: the earlier lines must stay a strict prefix and
	// must not be re-laid out.
	for i := 20; i < 40; i++ {
		sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("a%d", i), Kind: reducer.EntryAssistantText, Text: fmt.Sprintf("answer %d", i)})
	}
	l2 := transcript.LayoutTranscript(sm, 80, cache)
	if len(l2) <= len(l1) {
		t.Fatalf("append did not grow the transcript (%d -> %d)", len(l1), len(l2))
	}
	if !linesEqual(l1, l2[:len(l1)]) {
		t.Fatal("existing lines changed after appending entries (prefix instability)")
	}
	if added := cache.LayoutCalls - callsAfterFirst; added != 20 {
		t.Fatalf("appended 20 entries caused %d layout calls, want 20", added)
	}

	// Streaming delta on the trailing entry re-lays out only that entry.
	before := cache.LayoutCalls
	sm.Entries[len(sm.Entries)-1].Text += " …more"
	l3 := transcript.LayoutTranscript(sm, 80, cache)
	if got := cache.LayoutCalls - before; got != 1 {
		t.Fatalf("streaming delta caused %d layout calls, want 1", got)
	}
	if !linesEqual(l2[:len(l2)-1], l3[:len(l3)-1]) {
		t.Fatal("finished entries were re-laid out when the trailing entry changed")
	}
}

func linesEqual(a, b []transcript.Line) bool {
	if len(a) > len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestViewportFollowAndUnfollowOnScroll(t *testing.T) {
	v := transcript.NewViewport()
	v.Height = 10
	v.ContentChanged(100)
	if v.Top != 90 || !v.FollowTail {
		t.Fatalf("initial tail: Top=%d FollowTail=%v, want 90/true", v.Top, v.FollowTail)
	}
	v.ContentChanged(150) // 50 new lines arrive while following
	if v.Top != 140 || !v.FollowTail {
		t.Fatalf("follow append: Top=%d FollowTail=%v, want 140/true", v.Top, v.FollowTail)
	}

	// Reader scrolls up: new content must not steal the scroll position.
	v.ScrollBy(-30, 150)
	if v.Top != 110 || v.FollowTail {
		t.Fatalf("after scroll up: Top=%d FollowTail=%v, want 110/false", v.Top, v.FollowTail)
	}
	v.ContentChanged(200)
	if v.Top != 110 || v.FollowTail {
		t.Fatalf("append while scrolled up moved the viewport: Top=%d FollowTail=%v", v.Top, v.FollowTail)
	}

	// Scrolling back to the bottom re-enables tail following.
	v.ScrollBy(1000, 200)
	if !v.FollowTail || v.Top != 190 {
		t.Fatalf("scroll to bottom: Top=%d FollowTail=%v, want 190/true", v.Top, v.FollowTail)
	}
	v.ContentChanged(250)
	if v.Top != 240 || !v.FollowTail {
		t.Fatalf("after re-follow: Top=%d FollowTail=%v, want 240/true", v.Top, v.FollowTail)
	}

	// Scrolling above the top clamps to 0 and unfollows.
	v.ScrollBy(-10000, 250)
	if v.Top != 0 || v.FollowTail {
		t.Fatalf("scroll clamp: Top=%d FollowTail=%v, want 0/false", v.Top, v.FollowTail)
	}
}

func TestVirtualViewportOnlyLaysOutVisibleWindow(t *testing.T) {
	sm := &reducer.SessionModel{SessionID: "big"}
	const n = 10000
	for i := 0; i < n; i++ {
		switch i % 3 {
		case 0:
			sm.Entries = append(sm.Entries, reducer.Entry{
				ID: fmt.Sprintf("t%d", i), Kind: reducer.EntryToolCall, ToolCallID: fmt.Sprintf("tc%d", i),
				Title: fmt.Sprintf("tool %d", i), ToolStatus: "completed",
				RawOutput: fmt.Sprintf("row a %d\nrow b %d\nrow c %d", i, i, i),
			})
		case 1:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("a%d", i), Kind: reducer.EntryAssistantText, Text: fmt.Sprintf("assistant text %d", i)})
		default:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("u%d", i), Kind: reducer.EntryUser, Text: fmt.Sprintf("user request %d", i)})
		}
	}
	total := transcript.EstimateTotalHeight(sm, 100, nil)
	if total < n {
		t.Fatalf("estimated total %d too small for %d entries", total, n)
	}
	cache := transcript.NewRenderCache()
	top := total / 2
	res := transcript.RenderViewport(sm, 100, 30, top, cache)
	if res.Layouts > 100 {
		t.Fatalf("virtual viewport laid out %d entries (want <= 100) for a 30-line window", res.Layouts)
	}
	if len(res.Lines) != 30 {
		t.Fatalf("viewport returned %d lines, want 30", len(res.Lines))
	}
	for i, l := range res.Lines {
		if w := textutil.Width(l); w > 100 {
			t.Fatalf("line %d width %d > 100: %q", i, w, l)
		}
	}
	if cache.CachedEntries() > 100 {
		t.Fatalf("cache holds %d blocks after a single 30-line render", cache.CachedEntries())
	}
}

func TestToolCardCollapsesLongOutput(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		if i > 1 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "line-%02d", i)
	}
	sm := &reducer.SessionModel{Entries: []reducer.Entry{{
		ID: "t1", Kind: reducer.EntryToolCall, ToolCallID: "tc1",
		Title: "run tests", ToolStatus: "completed", RawOutput: b.String(),
	}}}
	lines := transcript.LayoutTranscript(sm, 100, transcript.NewRenderCache())
	got := joinLines(lines)
	for i := 1; i <= 5; i++ {
		if !strings.Contains(got, fmt.Sprintf("line-%02d", i)) {
			t.Fatalf("collapsed card missing first output line %d:\n%s", i, got)
		}
	}
	if strings.Contains(got, "line-06") {
		t.Fatalf("collapsed card shows line 6:\n%s", got)
	}
	if !strings.Contains(got, "30 lines") {
		t.Fatalf("collapsed card lacks the expand hint:\n%s", got)
	}
	if !strings.Contains(got, "✓ run tests") {
		t.Fatalf("card missing completed glyph/title:\n%s", got)
	}

	sm.Entries[0].Expanded = true
	expanded := joinLines(transcript.LayoutTranscript(sm, 100, transcript.NewRenderCache()))
	if !strings.Contains(expanded, "line-30") {
		t.Fatalf("expanded card missing last line:\n%s", expanded)
	}
}

func detailFixture() transcript.DetailModel {
	sm := &reducer.SessionModel{SessionID: "s1", FollowTail: true, Entries: []reducer.Entry{
		{ID: "u1", Kind: reducer.EntryUser, Text: "解释一下这段代码"},
		{ID: "k1", Kind: reducer.EntryThinking, Text: "先看文件，再给结论"},
		{ID: "a1", Kind: reducer.EntryAssistantText, Text: "这是中文段落，用来检查宽字符在窄列下的换行是否安全。\n第二行包含 code() 调用。"},
		{ID: "t1", Kind: reducer.EntryToolCall, ToolCallID: "tc1", Title: "read main.go", ToolKind: "read", ToolStatus: "completed", RawOutput: "package main\nfunc main() {}"},
		{ID: "t2", Kind: reducer.EntryToolCall, ToolCallID: "tc2", Title: "edit main.go", ToolKind: "edit", ToolStatus: "failed",
			RawOutput: "permission denied", Diffs: []reducer.DiffItem{{Path: "main.go", OldText: "a", NewText: "b"}}},
		{ID: "p1", Kind: reducer.EntryPlan, Text: "[x] read\n[~] edit"},
	}}
	return transcript.DetailModel{
		Title:      "s1 — 会话详情",
		Info:       "qiniu/conatus-free · ctx 12% · idle",
		Transcript: sm,
		Draft:      "继续",
		FollowTail: true,
	}
}

func TestDetailViewGoldenSizes(t *testing.T) {
	sizes := []struct{ w, h int }{{100, 32}, {60, 20}}
	dir := filepath.Join("..", "testdata", "transcript")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range sizes {
		m := detailFixture()
		out := transcript.RenderDetail(m, sz.w, sz.h, theme.Dark())
		lines := strings.Split(out, "\n")
		if len(lines) != sz.h {
			t.Fatalf("%dx%d: rendered %d lines, want %d", sz.w, sz.h, len(lines), sz.h)
		}
		for i, l := range lines {
			if w := textutil.Width(l); w != sz.w {
				t.Fatalf("%dx%d: line %d width %d != %d: %q", sz.w, sz.h, i, w, sz.w, l)
			}
		}
		name := fmt.Sprintf("detail_%dx%d.golden", sz.w, sz.h)
		p := filepath.Join(dir, name)
		got := out + "\n"
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", p, err)
		}
		if string(want) != got {
			t.Errorf("golden mismatch %s:\n--- want ---\n%s\n--- got ---\n%s", name, string(want), got)
		}
	}
}

func BenchmarkDetailViewRender10kEntries(b *testing.B) {
	sm := &reducer.SessionModel{SessionID: "big"}
	for i := 0; i < 10000; i++ {
		sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("e%d", i), Kind: reducer.EntryAssistantText, Text: fmt.Sprintf("line %d some content to wrap around", i)})
	}
	m := transcript.DetailModel{Title: "big", Info: "status", Transcript: sm, FollowTail: true}
	cache := transcript.NewRenderCache()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Cache = cache
		_ = transcript.RenderDetail(m, 100, 32, theme.Dark())
	}
}
