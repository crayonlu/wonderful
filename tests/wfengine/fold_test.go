package wfengine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// AC-02 (end to end): with a large external catalog the engine puts only the
// built-ins plus search_tools on the wire, not every deferred schema.
func TestFoldedCatalogShrinksRequestTools(t *testing.T) {
	reg := wftool.New(wftool.Options{FoldThreshold: 32})
	if err := reg.Register("read", fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "ok"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		if err := reg.RegisterFrom("mcp:srv", fmt.Sprintf("mcp__srv__t%d", i), fakeTool{
			fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
				return &wfcore.ToolResult{Content: "remote"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{
		{Text: "ok"}, {FinishReason: message.StopEndTurn},
	}}}}
	eng := wfengine.New(wfengine.Options{Provider: p, Registry: reg, Events: &sink2{}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m",
		Messages: []message.Message{user("u1", "hello")}}); err != nil {
		t.Fatal(err)
	}
	docs := p.toolDocs()
	if len(docs) != 1 {
		t.Fatalf("requests = %d, want 1", len(docs))
	}
	got := map[string]bool{}
	for _, d := range docs[0] {
		got[d.Name] = true
		if d.Name == "search_tools" && d.Description == "" {
			t.Fatal("search_tools reached the wire without a description")
		}
	}
	if !got["read"] || !got["search_tools"] {
		t.Fatalf("wire tools = %v, want read + search_tools", got)
	}
	if got["mcp__srv__t0"] {
		t.Fatalf("deferred tool leaked onto the wire: %v", got)
	}
	if len(docs[0]) != 2 {
		t.Fatalf("wire carried %d tools, want 2", len(docs[0]))
	}
}

// Control: without folding the same registry sends every tool, so the test
// above cannot pass by accident.
func TestUnfoldedCatalogSendsEveryTool(t *testing.T) {
	reg := wftool.New(wftool.Options{FoldThreshold: -1})
	for i := 0; i < 60; i++ {
		if err := reg.RegisterFrom("mcp:srv", fmt.Sprintf("mcp__srv__t%d", i), fakeTool{
			fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
				return &wfcore.ToolResult{Content: "remote"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{
		{Text: "ok"}, {FinishReason: message.StopEndTurn},
	}}}}
	eng := wfengine.New(wfengine.Options{Provider: p, Registry: reg, Events: &sink2{}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m",
		Messages: []message.Message{user("u1", "hello")}}); err != nil {
		t.Fatal(err)
	}
	if n := len(p.toolDocs()[0]); n != 60 {
		t.Fatalf("wire carried %d tools, want 60 with folding disabled", n)
	}
}
