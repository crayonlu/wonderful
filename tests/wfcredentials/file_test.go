package wfcredentials_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcredentials"
)

func TestFileStore0600AtomicResolveRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	s, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Insert(ctx, "qiniu/main", "sk-file"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", fi.Mode().Perm())
	}
	h, err := s.Resolve(ctx, "qiniu/main")
	if err != nil || h.Reveal() != "sk-file" {
		t.Fatalf("resolve: %v", err)
	}
	// env fallback is read-only and never written back
	t.Setenv("WF_CREDENTIAL_FALLBACK_REF", "sk-env")
	h, err = s.Resolve(ctx, "fallback/ref")
	if err != nil || h.Reveal() != "sk-env" {
		t.Fatalf("env fallback: %v", err)
	}
	// a loose mode is repaired to 0600 and reported as WF6301
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	s2, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if wfcore.CodeOf(s2.LastWarning()) != wfcore.WF6301 {
		t.Fatalf("loose mode warning = %v", s2.LastWarning())
	}
	fi, _ = os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("repaired mode = %o", fi.Mode().Perm())
	}
}

func TestCredentialsPluginProvidesInterface(t *testing.T) {
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(t.TempDir(), "credentials.toml"))
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{wfcredentials.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	defer run.Shutdown()
	store, ok := wfcore.Get[wfcore.CredentialStore](run.Ctx(wfcredentials.PluginID))
	if !ok {
		t.Fatal("credentials plugin did not Provide CredentialStore")
	}
	if _, err := store.Resolve(context.Background(), "missing/ref"); wfcore.CodeOf(err) != wfcore.WF6300 {
		t.Fatalf("want WF6300, got %v", err)
	}
}

func TestFileStoreRefreshSeesSiblingUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	s1, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Insert(context.Background(), "qiniu/main", "sk-one"); err != nil {
		t.Fatal(err)
	}
	s2, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.Insert(context.Background(), "qiniu/main", "sk-two"); err != nil {
		t.Fatal(err)
	}
	if err := s1.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	h, err := s1.Resolve(context.Background(), "qiniu/main")
	if err != nil || h.Reveal() != "sk-two" {
		t.Fatalf("refresh did not see sibling update: %v", err)
	}
}
