package prompt_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func TestPermissionModalShowsFullCommandAndPaths(t *testing.T) {
	cmd := "rm -rf /tmp/测试目录/缓存/*.log && cat /var/log/系统日志/app.log | grep -E 'ERROR|WARN' | tee /tmp/备份/输出.txt > /dev/null 2>&1 && " +
		strings.Repeat("echo-very-long-argument-", 20)
	if len(cmd) < 600 {
		t.Fatalf("test command too short: %d chars", len(cmd))
	}
	path := "/Users/某人/项目/非常长的目录名/子目录/更深一层/文件名字很长很长很长.go"
	m := prompt.PermissionModalModel{
		InteractionID: "i1", SessionID: "s1", ToolCallID: "tc1",
		Title:       "run the cleanup command",
		Kind:        "execute",
		CommandText: cmd,
		Locations:   []string{path},
		Options: []prompt.PermissionOption{
			{OptionID: "allow", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
		},
	}
	out := prompt.RenderPermissionModal(m, 100, 30, theme.Terminal())
	lines := strings.Split(out, "\n")
	if len(lines) != 30 {
		t.Fatalf("modal rendered %d lines, want 30", len(lines))
	}
	for i, l := range lines {
		if w := textutil.Width(l); w > 100 {
			t.Fatalf("line %d width %d > 100: %q", i, w, l)
		}
	}
	joined := strings.ReplaceAll(out, "\n", "")
	if !strings.Contains(joined, cmd) {
		t.Fatalf("full command not recoverable from render:\n%s", out)
	}
	if !strings.Contains(joined, path) {
		t.Fatalf("full path not recoverable from render:\n%s", out)
	}
	if strings.Contains(out, "…") {
		t.Fatalf("modal introduced an ellipsis into command/path output:\n%s", out)
	}
	// Agent-authored title is visually separated from the command body.
	if !strings.Contains(out, "agent says: "+strconv.Quote(m.Title)) {
		t.Fatalf("agent title not shown as quoted agent text:\n%s", out)
	}
	if !strings.Contains(out, "command:") || !strings.Contains(out, "path:") {
		t.Fatalf("command/path sections missing:\n%s", out)
	}
}

func TestPermissionModalEscAlwaysAnswers(t *testing.T) {
	base := prompt.PermissionModalModel{
		InteractionID: "i1", SessionID: "s1", Kind: "execute", CommandText: "rm -rf build",
		Options: []prompt.PermissionOption{
			{OptionID: "a1", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "a2", Name: "Allow always", Kind: "allow_always"},
			{OptionID: "r1", Name: "Reject once", Kind: "reject_once"},
			{OptionID: "r2", Name: "Reject always", Kind: "reject_always"},
		},
	}

	m, ans := prompt.HandlePermissionKey(base, prompt.Key{Kind: prompt.KeyEsc})
	if ans == nil {
		t.Fatal("Esc produced no protocol answer (modal closed silently)")
	}
	if ans.Outcome != "selected" || ans.OptionID != "r1" {
		t.Fatalf("Esc answer = %+v, want selected reject_once (r1)", ans)
	}
	if !m.Closed {
		t.Fatal("modal not closed after Esc")
	}

	// 'n' behaves like Esc.
	_, ans = prompt.HandlePermissionKey(base, prompt.Key{Kind: prompt.KeyChar, Char: 'n'})
	if ans == nil || ans.Outcome != "selected" || ans.OptionID != "r1" {
		t.Fatalf("'n' answer = %+v, want selected r1", ans)
	}

	// No reject option at all: Esc must answer cancelled.
	noReject := base
	noReject.Options = []prompt.PermissionOption{{OptionID: "a1", Name: "Allow", Kind: "allow_once"}}
	_, ans = prompt.HandlePermissionKey(noReject, prompt.Key{Kind: prompt.KeyEsc})
	if ans == nil || ans.Outcome != "cancelled" {
		t.Fatalf("Esc without reject option = %+v, want cancelled", ans)
	}

	// Digit shortcut answers that option directly.
	_, ans = prompt.HandlePermissionKey(base, prompt.Key{Kind: prompt.KeyChar, Char: '1'})
	if ans == nil || ans.Outcome != "selected" || ans.OptionID != "a1" {
		t.Fatalf("digit 1 answer = %+v, want selected a1", ans)
	}
}

func TestModalClosedByRemoteResolvedIgnoresLateKeys(t *testing.T) {
	m := prompt.PermissionModalModel{
		InteractionID: "i1", SessionID: "s1", Kind: "execute", CommandText: "rm -rf build",
		Options: []prompt.PermissionOption{
			{OptionID: "a1", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "r1", Name: "Reject", Kind: "reject_once"},
		},
	}
	m.CloseByRemote()
	if !m.Closed {
		t.Fatal("modal not closed by remote resolved broadcast")
	}
	if m.Note == "" {
		t.Fatal("remote-close note missing")
	}
	// Late keys must not produce any answer.
	for _, k := range []prompt.Key{
		{Kind: prompt.KeyChar, Char: 'y'},
		{Kind: prompt.KeyChar, Char: '1'},
		{Kind: prompt.KeyEnter},
		{Kind: prompt.KeyEsc},
	} {
		_, ans := prompt.HandlePermissionKey(m, k)
		if ans != nil {
			t.Fatalf("late key %+v produced answer %+v after remote resolve", k, ans)
		}
	}
}

func TestAskModalAnswersRoundTrip(t *testing.T) {
	qs := []prompt.AskQuestion{
		{ID: "q1", Question: "Pick one", Options: []prompt.AskOption{{Label: "A"}, {Label: "B"}}},
		{ID: "q2", Question: "Pick many", MultiSelect: true, Options: []prompt.AskOption{{Label: "X"}, {Label: "Y"}}},
		{ID: "q3", Question: "Pick or type", AllowCustom: true, Options: []prompt.AskOption{{Label: "Maybe"}}},
	}
	m := prompt.NewAskModal("i1", "s1", qs)
	var sub *prompt.AskSubmission

	// Q1: Down to "B", Enter.
	m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyDown})
	if sub != nil {
		t.Fatal("unexpected submission on Q1")
	}
	m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEnter})
	if sub != nil {
		t.Fatal("unexpected submission after Q1 Enter")
	}
	if m.Page != 1 {
		t.Fatalf("after Q1 page = %d, want 1", m.Page)
	}

	// Q2 (multi): Space checks X, Down, Space checks Y, Enter.
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeySpace})
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyDown})
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeySpace})
	m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEnter})
	if sub != nil || m.Page != 2 {
		t.Fatalf("after Q2: page=%d sub=%v", m.Page, sub)
	}

	// Q3: Down to the custom slot, Enter enters text input, type "custom", Enter submits.
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyDown})
	if m.Highlight != 1 {
		t.Fatalf("Q3 highlight = %d, want custom slot 1", m.Highlight)
	}
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEnter})
	if !m.CustomActive {
		t.Fatal("Enter on the custom slot did not enter text input")
	}
	for _, r := range "custom" {
		m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyChar, Char: r})
	}
	m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEnter})
	if sub == nil {
		t.Fatal("final Enter did not submit the form")
	}
	if sub.Cancelled {
		t.Fatalf("submission unexpectedly cancelled: %+v", sub)
	}
	if len(sub.Answers) != 3 {
		t.Fatalf("answers = %+v, want 3 items", sub.Answers)
	}
	if sub.Answers[0].ID != "q1" || strings.Join(sub.Answers[0].Selected, ",") != "B" {
		t.Fatalf("Q1 answer = %+v, want B", sub.Answers[0])
	}
	if sub.Answers[1].ID != "q2" || strings.Join(sub.Answers[1].Selected, ",") != "X,Y" {
		t.Fatalf("Q2 answer = %+v, want X,Y", sub.Answers[1])
	}
	if sub.Answers[2].ID != "q3" || sub.Answers[2].Custom == nil || *sub.Answers[2].Custom != "custom" {
		t.Fatalf("Q3 answer = %+v, want custom text", sub.Answers[2])
	}

	// Esc cancels the form.
	m2 := prompt.NewAskModal("i2", "s1", qs)
	_, sub = prompt.HandleAskKey(m2, prompt.Key{Kind: prompt.KeyEsc})
	if sub == nil || !sub.Cancelled {
		t.Fatalf("Esc submission = %+v, want cancelled", sub)
	}
}

func TestDraftSurvivesSessionSwitch(t *testing.T) {
	store := prompt.NewDraftStore()
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, fmt.Sprintf("第%d行 draft content %d", i, i))
	}
	draftA := strings.Join(lines, "\n")
	store.Set("A", draftA)
	if got := store.Get("A"); got != draftA {
		t.Fatalf("draft A not stored byte-for-byte")
	}
	disp := store.Display("A")
	if !strings.Contains(disp, "[Pasted 20 lines]") {
		t.Fatalf("long paste not collapsed in editor display:\n%s", disp)
	}
	if strings.Count(disp, "\n") > 2 {
		t.Fatalf("collapsed display still shows every line:\n%s", disp)
	}

	// Switch to B and type something else.
	store.Set("B", "另一句话")
	if got := store.Get("B"); got != "另一句话" {
		t.Fatalf("draft B = %q", got)
	}
	// Switch back to A: draft is byte-identical.
	if got := store.Get("A"); got != draftA {
		t.Fatalf("draft A lost after session switch")
	}
	if got := store.Get("B"); got != "另一句话" {
		t.Fatalf("draft B lost after session switch")
	}

	// Submit expands the paste back to the full original text and records history.
	submitted := store.Submit("A")
	if submitted != draftA {
		t.Fatalf("submit did not return the full pasted text")
	}
	if store.Get("A") != "" {
		t.Fatalf("draft not cleared after submit: %q", store.Get("A"))
	}
	prev, ok := store.HistoryPrev("A")
	if !ok || prev != draftA {
		t.Fatalf("history prev = (%q,%v), want full draft", prev, ok)
	}
}

func TestDraftHistoryBounded(t *testing.T) {
	store := prompt.NewDraftStore()
	for i := 0; i < 60; i++ {
		store.Set("A", fmt.Sprintf("prompt %d", i))
		store.Submit("A")
	}
	h := store.History("A")
	if len(h) != prompt.MaxHistory {
		t.Fatalf("history length = %d, want %d", len(h), prompt.MaxHistory)
	}
	if h[0] != "prompt 10" || h[len(h)-1] != "prompt 59" {
		t.Fatalf("history bounds = %q..%q", h[0], h[len(h)-1])
	}
}
