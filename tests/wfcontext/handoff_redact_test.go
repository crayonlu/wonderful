package wfcontext_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontext"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// The handoff file is a second egress of model-produced text: the summary it
// contains can quote a secret, so the compactor's redactor must apply to the
// file on disk just as the durable log applies it to the entry.
func TestHandoffFileIsRedacted(t *testing.T) {
	const secret = "sk-HANDOFF-55667788"
	dir := t.TempDir()
	cfg := testConfig()
	cfg.HandoffDir = dir

	sum := &fakeSum{fn: func([]message.Message, int) (wfcontext.SummaryOut, error) {
		return wfcontext.SummaryOut{
			Text: "## Goal\n\nThe user stored " + secret + " and asked for a deploy.",
			Stop: message.StopEndTurn,
		}, nil
	}}
	c := wfcontext.New(cfg, wfcontext.Estimator{}, sum)
	c.SetRedactor(func(v string) string { return strings.ReplaceAll(v, secret, "[REDACTED:openai:1]") })

	out, err := c.Compact(context.Background(), history(6, 260))
	if err != nil {
		t.Fatal(err)
	}
	if out == nil || out.Event == nil {
		t.Fatalf("no compaction: %+v", out)
	}
	files, err := filepath.Glob(filepath.Join(dir, "handoff-*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no handoff file written (err=%v)", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("plaintext secret in %s", f)
		}
	}
}
