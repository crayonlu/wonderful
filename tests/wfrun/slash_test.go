package wfrun_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// AC-4: a prompt that starts with a slash is ordinary user text: it reaches the
// model verbatim and never triggers context compaction or any command.
func TestHeadlessSlashInputIsText(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(
		wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 4, Output: 1, Total: 5})))
	sb := wftestkit.NewSandbox(t)
	res := runApprovalBinary(t, []string{
		"run", "--prompt", "/compact", "--output-format", "json", "--session-id", "slash-1",
	}, sb, map[string]string{
		"WF_CONFIG":      writeConfig(t, p.BaseURL()),
		"WF_SESSION_DIR": sb.State + "/sessions",
		"WF_FAKE_KEY":    "test-key",
	})
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	bodies := p.Bodies()
	if len(bodies) == 0 {
		t.Fatal("model saw no requests")
	}
	// The last user message in the request must carry the literal text.
	last := bodies[len(bodies)-1]
	if !strings.Contains(last, `"/compact"`) {
		t.Fatalf("model did not receive the literal /compact text; request = %s", last)
	}
	// And no compaction entry may exist in the durable session.
	mgr, err := wfdurable.OpenManager(sb.State + "/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	sess, err := mgr.Open("slash-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range sess.Entries(wfdurable.RootConversationID) {
		if e.Kind == wfdurable.KindCompaction {
			t.Fatalf("a /compact prompt produced a compaction entry: %+v", e)
		}
	}
}
