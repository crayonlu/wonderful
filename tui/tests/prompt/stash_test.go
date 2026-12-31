package prompt_test

import (
	"testing"

	"github.com/crayonlu/wonderful/tui/prompt"
)

func TestDraftStoreStashAndRestore(t *testing.T) {
	store := prompt.NewDraftStore()
	store.Set("s1", "half written prompt")
	if restored := store.Stash("s1"); restored {
		t.Fatal("stash of a non-empty draft reported restore")
	}
	if store.Get("s1") != "" {
		t.Fatalf("draft after stash = %q, want empty", store.Get("s1"))
	}
	if !store.HasStash("s1") {
		t.Fatal("stash missing after Ctrl+S")
	}
	if restored := store.Stash("s1"); !restored {
		t.Fatal("empty composer did not restore stash")
	}
	if store.Get("s1") != "half written prompt" {
		t.Fatalf("restored draft = %q", store.Get("s1"))
	}
	if store.HasStash("s1") {
		t.Fatal("stash still present after restore")
	}
}
