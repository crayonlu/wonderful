package prompt_test

import (
	"testing"

	"github.com/crayonlu/wonderful/tui/prompt"
)

func TestAskCustomSpaceEscAndPageBack(t *testing.T) {
	m := prompt.NewAskModal("i1", "s1", []prompt.AskQuestion{
		{ID: "q1", Question: "Pick", Options: []prompt.AskOption{{Label: "A"}, {Label: "B"}}, MultiSelect: true},
		{ID: "q2", Question: "Custom?", AllowCustom: true, Options: []prompt.AskOption{{Label: "X"}}},
	})
	m.Checked[0][0] = true
	// Advance to page 2.
	m, sub := prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEnter})
	if sub != nil || m.Page != 1 {
		t.Fatalf("expected page 2, got page=%d sub=%+v", m.Page, sub)
	}
	// Highlight Other (index 1) and focus it.
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyDown})
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEnter})
	if !m.CustomActive {
		t.Fatal("Other row Enter did not enter custom edit")
	}
	// Space must insert a space in custom text.
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyChar, Char: 'h'})
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeySpace})
	m, _ = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyChar, Char: 'i'})
	if m.Custom[1] != "h i" {
		t.Fatalf("custom text with space = %q, want 'h i'", m.Custom[1])
	}
	// First Esc exits custom edit only, keeping survey open.
	m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEsc})
	if sub != nil || m.Closed || m.CustomActive {
		t.Fatalf("Esc in custom edit closed survey: closed=%v active=%v sub=%+v", m.Closed, m.CustomActive, sub)
	}
	// Second Esc (or Left) on page 2 goes back to page 1 preserving page 1 answers.
	m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEsc})
	if sub != nil || m.Page != 0 || m.Closed {
		t.Fatalf("Esc on page 2 did not return to page 1: page=%d sub=%+v", m.Page, sub)
	}
	if !m.Checked[0][0] {
		t.Fatal("page back lost page 1 selection")
	}
}
