package wfrun_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// AC-206-03/04 end to end: the first request carries only the summary, and the
// body appears after the model asks for it.
func TestSkillSummaryThenBodyOnDemand(t *testing.T) {
	ws := t.TempDir()
	dir := filepath.Join(ws, ".wf", "skills", "deploy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := "---\nname: deploy\ndescription: Ship a build\nwhen: a release is requested\n---\n\nBODY_SENTINEL run make release\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	call := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "load_skill", `{"name":"deploy"}`))
	done := wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil))
	p := wftestkit.StartFakeProvider(t, call, done)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", ws)

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "sk")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "ship it", SessionID: "sk"}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	bodies := p.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("requests = %d", len(bodies))
	}
	if !strings.Contains(bodies[0], "Ship a build") || !strings.Contains(bodies[0], "a release is requested") {
		t.Fatalf("summary missing from the first request:\n%s", bodies[0])
	}
	if strings.Contains(bodies[0], "BODY_SENTINEL") {
		t.Fatal("skill body leaked into the first request")
	}
	if !strings.Contains(bodies[1], "BODY_SENTINEL") {
		t.Fatalf("body not injected after load_skill:\n%s", bodies[1])
	}
	// The frozen prefix still does not contain the body.
	if strings.Contains(systemOf(t, bodies[1]), "BODY_SENTINEL") {
		t.Fatal("body leaked into the system prompt")
	}
}

func systemOf(t *testing.T, body string) string {
	t.Helper()
	msgs := requestMessages(t, body)
	if len(msgs) == 0 {
		t.Fatal("no messages")
	}
	return string(msgs[0])
}
