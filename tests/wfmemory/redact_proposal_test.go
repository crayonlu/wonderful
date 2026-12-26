package wfmemory_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfmemory"
	"github.com/crayonlu/wonderful/internal/wfredact"
)

// A model-proposed memory containing a credential is redacted before it reaches
// the inbox, and accepting it never writes the secret into the topic files.
// The user-facing `remember` path stays verbatim (a human chose that text).
func TestModelProposalRedactsSecretsBeforeDisk(t *testing.T) {
	s, cfg := newStore(t, nil)
	defer s.Close()
	red := wfredact.New(true, nil)
	s.SetRedactor(red.Redact)

	const secret = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcd"
	id, err := s.Propose(context.Background(), wfmemory.Proposal{
		Scope: wfmemory.ScopeProject, Action: wfmemory.ActionAdd,
		Text:   "Run deploy with key " + secret,
		Reason: "CI uses " + secret,
	})
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	assertNoSecretOnDisk(t, cfg.Root, secret)

	if err := s.Accept(context.Background(), id); err != nil {
		t.Fatalf("accept: %v", err)
	}
	assertNoSecretOnDisk(t, cfg.Root, secret)

	// And the accepted topic still contains the redacted placeholder, so the
	// fact itself was not lost.
	entries, err := filepath.Glob(filepath.Join(cfg.Root, "project", "topics", "*.md"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("no topic files written: %v", err)
	}
	found := false
	for _, f := range entries {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "Run deploy with key [REDACTED:") {
			found = true
		}
	}
	if !found {
		t.Fatal("accepted topic does not carry the redacted memory text")
	}
}

func assertNoSecretOnDisk(t *testing.T, root, secret string) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(b), secret) {
			t.Errorf("secret leaked into %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
