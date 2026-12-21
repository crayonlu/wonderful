package wfsession_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	_ "github.com/crayonlu/wonderful/internal/wfsession"
)

func TestSQLitePluginProvidesDurableSession(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.db")
	t.Setenv("WF_SESSION_DB", path)
	t.Setenv("WF_CONFIG", "")

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{
		Enable: []wfcore.PluginID{"session.sqlite"},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	sess, ok := wfcore.Get[*wfdurable.Session](run.Ctx("session.sqlite"))
	if !ok {
		t.Fatal("session.sqlite did not provide a Session")
	}
	if _, err := sess.AppendUser(context.Background(), wfdurable.RootConversationID, "hi"); err != nil {
		t.Fatal(err)
	}
	run.Shutdown()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database not created: %v", err)
	}

	store, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	reopened, err := wfdurable.Open(store)
	if err != nil {
		t.Fatal(err)
	}
	entries := reopened.Entries(wfdurable.RootConversationID)
	if len(entries) != 1 || entries[0].Kind != wfdurable.KindUser {
		t.Fatalf("entries = %+v", entries)
	}
}
