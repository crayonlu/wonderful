package wfcontext_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"

	"github.com/crayonlu/wonderful/internal/wfcontext"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// This test exists because the handoff file was written unredacted: the plugin
// resolved redact.default eagerly in its own Init, but the shipped graph
// initialises context.compact before redact.default, so the lookup was nil and
// identity was installed. Instantiating the real graph and asserting on the
// installed choke point is the only way to catch that ordering bug.

// testConfigWindow is the compact window used by the other compaction tests, so
// a handful of turns is enough to trigger a level-2 summary.
const testConfigWindow = `window_tokens = 8000
compact_ratio = 0.5
tail_keep = 1000
reserve_tokens = 500
prune_protect_tokens = 500
prune_protect_turns = 1
prune_min_reclaim = 10
prune_batch = 100000
max_summary_tokens = 256
summary_timeout_secs = 5
`

// instantiate builds the real plugin graph exactly as `wf run` would, in the
// shipped order, and returns the running context.
func instantiate(t *testing.T, handoffDir string, disable []wfcore.PluginID) (*wfcontext.Compactor, func()) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "config.toml")
	body := `[plugins.options.context.compact]
` + testConfigWindow + "handoff_dir = \"" + handoffDir + "\"\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", cfg)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless", Disable: disable})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	cx := run.Ctx(wfcontext.PluginID)
	if cx == nil {
		t.Fatalf("context.compact is not in the resolved graph")
	}
	c, ok := wfcore.Get[*wfcontext.Compactor](cx)
	if !ok {
		t.Fatalf("context.compact did not provide a compactor")
	}
	return c, run.Shutdown
}

func withSecretSummary(t *testing.T, c *wfcontext.Compactor, secret string) {
	t.Helper()
	c.SetSummarizer(&fakeSum{fn: func([]message.Message, int) (wfcontext.SummaryOut, error) {
		return wfcontext.SummaryOut{
			Text: "## Goal\n\nThe key is " + secret + "; deploy it now.",
			Stop: message.StopEndTurn,
		}, nil
	}})
}

func handoffFiles(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "handoff-*.md"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// With redact.default enabled, the compactor installed a real choke point and
// the handoff file carries no secret.
func TestGraphInstallsHandoffRedaction(t *testing.T) {
	const secret = "sk-graph77889911abcdefghijklmnopqrstuv"
	dir := t.TempDir()
	c, shutdown := instantiate(t, dir, nil)
	defer shutdown()

	if !c.RedactorInstalled() {
		t.Fatalf("compactor installed no redactor: the plugin graph did not wire redact.default")
	}
	withSecretSummary(t, c, secret)

	out, err := c.Compact(context.Background(), history(6, 260))
	if err != nil {
		t.Fatal(err)
	}
	if out == nil || out.Event == nil {
		t.Fatalf("no compaction produced: %+v", out)
	}
	files := handoffFiles(t, dir)
	if len(files) == 0 {
		t.Fatalf("no handoff file written to %s", dir)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("plaintext secret in %s:\n%s", f, b)
		}
	}
	// The event itself still carries the raw summary: redaction of that copy
	// happens at the durable-log layer (Session.SetRedactor), covered by
	// TestRecordCompactionIsRedacted in tests/wfdurable. This test owns the
	// on-disk handoff file, which has no log layer behind it.
}

// Control: with redaction disabled the same graph must leave the secret in
// place. Without this the test above could not tell a working redactor from a
// file that was never written.
func TestGraphWithoutRedactorLeavesSummaryIntact(t *testing.T) {
	const secret = "sk-graph11223344abcdefghijklmnopqrstuv"
	dir := t.TempDir()
	c, shutdown := instantiate(t, dir, []wfcore.PluginID{"redact.default"})
	defer shutdown()
	withSecretSummary(t, c, secret)

	out, err := c.Compact(context.Background(), history(6, 260))
	if err != nil {
		t.Fatal(err)
	}
	if out == nil || out.Event == nil {
		t.Fatalf("no compaction produced: %+v", out)
	}
	if c.RedactorInstalled() {
		t.Fatalf("redactor installed although redact.default is disabled")
	}
	if !strings.Contains(out.Event.Summary, secret) {
		t.Fatalf("summary was modified without redaction: %s", out.Event.Summary)
	}
}
