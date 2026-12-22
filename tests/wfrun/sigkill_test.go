package wfrun_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// BF-D4.2: a SIGKILL mid-stream leaves a recoverable transcript; the next run
// with the same session succeeds and the log stays readable.
func TestSIGKILLThenResume(t *testing.T) {
	slow := wftestkit.TextStep(wftestkit.SSEOpenAIText("late", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6}))
	delay := 800
	slow.ChunkDelayMS = &delay
	fast := wftestkit.TextStep(wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6}))
	p := wftestkit.StartFakeProvider(t, slow, fast)

	sb := wftestkit.NewSandbox(t)
	cfg := writeConfig(t, p.BaseURL())
	extra := map[string]string{"WF_CONFIG": cfg, "WF_FAKE_KEY": "test-key"}

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	_, _ = wftestkit.RunBinary(ctx, wfBinary(t),
		[]string{"run", "--prompt", "hi", "--session-id", "kill-1", "--output-format", "json"}, sb, extra)
	cancel()

	res, err := wftestkit.RunBinary(context.Background(), wfBinary(t),
		[]string{"run", "--prompt", "hi again", "--session-id", "kill-1", "--output-format", "json"}, sb, extra)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("resume exit %d: %s%s", res.ExitCode, res.Stdout, res.Stderr)
	}
	dir := filepath.Join(sb.State, "wonderful", "sessions")
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open("kill-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Entries(wfdurable.RootConversationID)) == 0 {
		t.Fatal("session is empty after kill and resume")
	}
}
