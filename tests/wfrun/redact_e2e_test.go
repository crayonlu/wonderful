package wfrun_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// End-to-end proof that a real `wf run` installs the session redactor from the
// graph: the plugin wiring lives in run.go, so only driving the shipped entry
// point proves it. A unit test that calls Session.SetRedactor itself would pass
// even if run.go never did.
func TestRunRedactsPromptInSessionDB(t *testing.T) {
	// Matches redact.default's openai_key detector (sk- + 20 or more).
	const secret = "sk-runredact1234567890abcdefghijklmn"
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})),
	)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	ctx := context.Background()

	if _, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
		Prompt: "please use " + secret + " to deploy", SessionID: "redact-1",
		Model: "fake/model", MaxTurns: 1,
	}); err != nil {
		t.Fatal(err)
	}

	dir := os.Getenv("WF_SESSION_DIR")
	scanned := 0
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		scanned++
		if strings.Contains(string(b), secret) {
			t.Fatalf("plaintext secret in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatalf("no session files under %s", dir)
	}

	// And the prompt really was stored, redacted rather than dropped.
	found := false
	err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(b), "REDACTED") {
			found = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("no redaction placeholder was written; the prompt may have been dropped instead")
	}
}
