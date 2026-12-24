package wfengine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcodemode"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// The defining property of code mode: a script may call ten tools, and the
// model sees one result, not ten. Nested outcomes never become tool results in
// the request stream.
func TestCodemodeNestedCallsStayOutOfContext(t *testing.T) {
	var nested int
	reg := wftool.New(wftool.Options{})
	echo := fakeTool{fn: func(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
		nested++
		return &wfcore.ToolResult{Content: `{"ok":true}`}, nil
	}}
	if err := reg.Register("echo", echo); err != nil {
		t.Fatal(err)
	}
	cm := &wfcodemode.Tool{
		Registry: func() wfcore.ToolRegistry { return reg },
		Timeout:  5 * time.Second,
	}
	if err := reg.Register("codemode", cm); err != nil {
		t.Fatal(err)
	}

	code := `for (let i=0;i<10;i++) { tools.echo({i:i}); } text("10 calls done"); return 10;`
	args, _ := json.Marshal(map[string]string{"code": code})
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{
			{ToolCall: &message.ItemToolCall{ID: "c1", Name: "codemode", Arguments: args}},
			{FinishReason: message.StopToolUse},
		}},
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Registry: reg, Events: &sink2{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m",
		Messages: []message.Message{user("u1", "run the script")}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s", out.Reason.Kind)
	}
	if nested != 10 {
		t.Fatalf("nested calls = %d, want 10", nested)
	}
	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2 (one tool turn, one answer)", len(reqs))
	}
	results := 0
	for _, it := range reqs[1] {
		tr, ok := it.(message.ItemToolResult)
		if !ok {
			continue
		}
		results++
		if strings.HasPrefix(string(tr.ID), "cm-") {
			t.Fatalf("nested tool result %q leaked into the request", tr.ID)
		}
	}
	if results != 1 {
		t.Fatalf("tool results in the request = %d, want exactly 1 (codemode's own)", results)
	}
}
