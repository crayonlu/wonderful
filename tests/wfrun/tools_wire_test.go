package wfrun_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// Regression guard: fake providers happily emit tool calls without any `tools`
// field in the request, which hid a P0 where `Request.Tools` was never populated.
// Assert on the actual HTTP request bytes sent by goai.
func TestProviderRequestDeclaresToolsOnWire(t *testing.T) {
	sse := wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 10, Output: 2, Total: 12})
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(sse))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
		Prompt: "hi", SessionID: "wire-tools", Model: "fake/model", MaxTurns: 1,
	}); err != nil {
		t.Fatal(err)
	}
	bodies := p.Bodies()
	if len(bodies) == 0 {
		t.Fatal("no request reached the provider")
	}
	var body struct {
		Tools []struct {
			Type     string `json:"type"`
			Function struct {
				Name       string          `json:"name"`
				Parameters json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) < 5 {
		t.Fatalf("expected native tools in the request body, got %d: %s", len(body.Tools), bodies[0])
	}
	names := map[string]bool{}
	for _, tool := range body.Tools {
		names[tool.Function.Name] = true
		if len(tool.Function.Parameters) == 0 {
			t.Fatalf("tool %s has no parameters schema", tool.Function.Name)
		}
	}
	for _, required := range []string{"read", "write", "run_shell"} {
		if !names[required] {
			t.Fatalf("tool %s missing from native tools list: %s", required, strings.Join(mapKeys(names), ","))
		}
	}
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
