package wftool_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// Activation persists across session lifetimes through the `wf.tools` document:
// run 1 retrieves a deferred tool via search_tools; after closing and reopening
// SQLite, run 2's registry (a fresh instance) has the tool visible with no
// second search_tools call.
func TestActivationPersistsAcrossSessions(t *testing.T) {
	db := filepath.Join(t.TempDir(), "sess.db")
	openSession := func() (*wfdurable.Session, func()) {
		st, err := wfdurable.OpenSQLite(db)
		if err != nil {
			t.Fatal(err)
		}
		s, err := wfdurable.Open(st)
		if err != nil {
			t.Fatal(err)
		}
		return s, func() { _ = s.Close() }
	}

	// Run 1: activate via search_tools and persist through the hook.
	s1, close1 := openSession()
	r1 := wftool.New(wftool.Options{FoldThreshold: 1})
	_ = r1.Register("read", descTool{desc: "builtin", schema: objSchema})
	_ = r1.RegisterFrom("mcp:srv", "mcp__srv__unique", descTool{desc: "special gadget", schema: objSchema})
	ctx := context.Background()
	r1.SetActivationHook(func(names []string) {
		_, err := s1.Commit(ctx, func(tx *wfdurable.Tx) error {
			return tx.PutDocument(wfdurable.RootConversationID, "wf.tools", 1, map[string]any{"activated": names})
		})
		if err != nil {
			t.Error(err)
		}
	})
	if hasName(r1.Catalog(), "mcp__srv__unique") {
		t.Fatal("deferred tool must be folded initially")
	}
	if _, err := r1.ExecuteBatch(ctx, []wfcore.ToolCall{
		{ID: "s1", Name: "search_tools", Args: json.RawMessage(`{"query":"gadget"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if !hasName(r1.Catalog(), "mcp__srv__unique") {
		t.Fatal("search did not activate the tool")
	}
	close1()

	// Run 2: fresh registry, restore from the persisted document like wfrun does.
	s2, close2 := openSession()
	defer close2()
	r2 := wftool.New(wftool.Options{FoldThreshold: 1})
	_ = r2.Register("read", descTool{desc: "builtin", schema: objSchema})
	_ = r2.RegisterFrom("mcp:srv", "mcp__srv__unique", descTool{desc: "special gadget", schema: objSchema})
	doc, ok := s2.Document(wfdurable.RootConversationID, "wf.tools")
	if !ok {
		t.Fatal("wf.tools document was not persisted")
	}
	var saved struct {
		Activated []string `json:"activated"`
	}
	if err := json.Unmarshal(doc.Value, &saved); err != nil || len(saved.Activated) != 1 {
		t.Fatalf("saved activation = %s (err=%v)", doc.Value, err)
	}
	r2.RestoreActivated(saved.Activated)
	if !hasName(r2.Catalog(), "mcp__srv__unique") {
		t.Fatal("resumed session must see the previously retrieved tool without re-searching")
	}
}

// RestoreActivated must ignore built-in or unknown names so a stale document
// cannot force hidden built-ins into the catalog.
func TestRestoreActivatedIgnoresUnknownNames(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: 1})
	_ = r.Register("read", descTool{desc: "builtin", schema: objSchema})
	_ = r.RegisterFrom("mcp:srv", "mcp__srv__a", descTool{desc: "a", schema: objSchema})
	_ = r.RegisterFrom("mcp:srv", "mcp__srv__b", descTool{desc: "b", schema: objSchema})
	r.RestoreActivated([]string{"mcp__srv__a", "mcp__srv__b"})
	// Both activated -> none deferred; restore with unknown name afterwards is a no-op.
	r.RestoreActivated([]string{"does_not_exist"})
	cat := r.Catalog()
	if hasName(cat, "search_tools") {
		t.Fatal("no deferred tools remain; folding should not be active")
	}
}
