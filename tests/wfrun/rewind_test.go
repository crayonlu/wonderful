package wfrun_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// AC-04 end to end: after a conversation rewind the next request carries only
// the surviving history.
func TestRewindTruncatesNextRequest(t *testing.T) {
	ok := func(text string) wftestkit.Step {
		return wftestkit.TextStep(wftestkit.SSEOpenAIText(text, "stop", nil))
	}
	p := wftestkit.StartFakeProvider(t, ok("one"), ok("two"), ok("three"))
	cfg := writeConfig(t, p.BaseURL())
	sandboxEnv(t, cfg)
	sessDir, ws, dataHome := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("WF_SESSION_DIR", sessDir)
	t.Setenv("WF_SESSION_ID", "rw")
	t.Setenv("WF_WORKSPACE", ws)
	t.Setenv("XDG_DATA_HOME", dataHome)

	runOnce := func(prompt string) {
		t.Helper()
		var out bytes.Buffer
		w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "rw")
		if _, err := run(t, wfcli.HeadlessRequest{Prompt: prompt, SessionID: "rw"}, w); err != nil {
			t.Fatal(err)
		}
	}
	runOnce("one")
	runOnce("two")

	sb := wftestkit.NewSandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{"rewind", "to", "1", "--conversation"}, sb, map[string]string{
		"WF_CONFIG": cfg, "WF_FAKE_KEY": "test-key",
		"WF_SESSION_DIR": sessDir, "WF_SESSION_ID": "rw",
		"WF_WORKSPACE": ws, "XDG_DATA_HOME": dataHome,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("rewind exit = %d\n%s", res.ExitCode, res.Stderr)
	}
	if !strings.Contains(res.Stdout, "rewound to 1") {
		t.Fatalf("rewind output = %q", res.Stdout)
	}

	runOnce("three")
	bodies := p.Bodies()
	if len(bodies) != 3 {
		t.Fatalf("requests = %d", len(bodies))
	}
	if strings.Contains(bodies[2], `"two"`) {
		t.Fatalf("rewound request still carries the abandoned turn:\n%s", bodies[2])
	}
	if !strings.Contains(bodies[2], `"one"`) {
		t.Fatalf("rewound request lost the surviving turn:\n%s", bodies[2])
	}
}
