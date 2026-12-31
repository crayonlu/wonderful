package wfdurable_test

import (
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func TestManagerForkCopiesIndependentSession(t *testing.T) {
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	src, err := mgr.Open("src-1")
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	mustCommit(t, src, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 1, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "hello fork"}}, Gen: 1,
		}}, nil)
		return nil
	})
	mustCommit(t, src, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindAssistant, 1, []message.Message{message.ItemAssistant{
			Content: []message.AssistantBlock{{Type: "text", Text: "copied history"}}, Gen: 1,
		}}, nil)
		return nil
	})
	srcSeq := src.Seq()
	srcEntries := src.Entries(conv)
	if len(srcEntries) != 2 {
		t.Fatalf("source entries = %d, want 2", len(srcEntries))
	}

	if err := mgr.Fork("src-1", "dst-1"); err != nil {
		t.Fatal(err)
	}
	if src.Seq() != srcSeq {
		t.Fatalf("source seq changed: got %d want %d", src.Seq(), srcSeq)
	}
	if got := src.Entries(conv); len(got) != len(srcEntries) {
		t.Fatalf("source entries after fork = %d, want %d", len(got), len(srcEntries))
	}

	dst, err := mgr.Open("dst-1")
	if err != nil {
		t.Fatal(err)
	}
	dstEntries := dst.Entries(conv)
	if len(dstEntries) != len(srcEntries) {
		t.Fatalf("forked entries = %d, want %d", len(dstEntries), len(srcEntries))
	}
	if got, want := entryTexts(dstEntries), entryTexts(srcEntries); !sameStrings(got, want) {
		t.Fatalf("forked texts = %v, want %v", got, want)
	}

	mustCommit(t, dst, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 2, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "only on dest"}}, Gen: 2,
		}}, nil)
		return nil
	})
	if got := len(src.Entries(conv)); got != 2 {
		t.Fatalf("source entries after dest append = %d, want 2", got)
	}
	if got := len(dst.Entries(conv)); got != 3 {
		t.Fatalf("dest entries after dest append = %d, want 3", got)
	}

	mustCommit(t, src, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 2, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "only on source"}}, Gen: 2,
		}}, nil)
		return nil
	})
	if got := len(dst.Entries(conv)); got != 3 {
		t.Fatalf("dest entries after source append = %d, want 3", got)
	}

	if err := mgr.Fork("src-1", "dst-1"); err == nil {
		t.Fatal("Fork onto an existing destination succeeded")
	}
	if err := mgr.Fork("bad id", "dst-2"); err == nil {
		t.Fatal("Fork accepted an invalid source id")
	}
	if err := mgr.Fork("src-1", "also bad"); err == nil {
		t.Fatal("Fork accepted an invalid destination id")
	}
}

func entryTexts(entries []wfdurable.Entry) []string {
	var out []string
	for _, e := range entries {
		for _, m := range e.Model {
			switch v := m.(type) {
			case message.ItemUser:
				for _, c := range v.Content {
					out = append(out, c.Text)
				}
			case message.ItemAssistant:
				for _, b := range v.Content {
					out = append(out, b.Text)
				}
			}
		}
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
