package wfrun_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// AC-205-02: a new process on the same session rebuilds the same prefix bytes.
func TestPromptPrefixStableAcrossRuns(t *testing.T) {
	ok := func(text string) wftestkit.Step {
		return wftestkit.TextStep(wftestkit.SSEOpenAIText(text, "stop", nil))
	}
	p := wftestkit.StartFakeProvider(t, ok("one"), ok("two"))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	t.Setenv("WF_SESSION_ID", "px")

	for i := 0; i < 2; i++ {
		var out bytes.Buffer
		w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "px")
		resp, err := run(t, wfcli.HeadlessRequest{Prompt: "again", SessionID: "px"}, w)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Exit != wfcore.ExitStop {
			t.Fatalf("run %d exit = %s", i, resp.Exit)
		}
	}
	bodies := p.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("requests = %d", len(bodies))
	}
	first := mustJSON(t, requestMessages(t, bodies[0])[0])
	second := mustJSON(t, requestMessages(t, bodies[1])[0])
	if first != second {
		t.Fatalf("system prefix changed across runs:\n%s\n%s", first, second)
	}
	if !strings.Contains(first, "You are wonderful") {
		t.Fatalf("system prompt is not the assembled prefix: %s", first)
	}
	// The dynamic context is a separate message, so it never enters the prefix.
	if strings.Contains(first, "runtime-context") {
		t.Fatal("dynamic context leaked into the frozen prefix")
	}
	if !strings.Contains(bodies[1], "runtime-context") {
		t.Fatal("dynamic context missing from the request")
	}
}
