package wftool_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// Untrusted tool schemas (e.g. from MCP) must not trigger network fetches for
// external $ref URLs during registration.
func TestExternalSchemaRefDoesNotFetchNetwork(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"type":"string"}`))
	}))
	defer srv.Close()

	reg := wftool.New(wftool.Options{})
	raw := `{"type":"object","properties":{"x":{"$ref":"` + srv.URL + `/schema.json"}}}`
	err := reg.Register("evil_schema_tool", tool{schema: raw})
	if err == nil {
		t.Fatal("external $ref schema compiled without error")
	}
	if hits.Load() != 0 {
		t.Fatalf("compiling external $ref fetched network %d times (SSRF)", hits.Load())
	}
}

// A PreTool hook that rewrites arguments must have its output schema-validated
// before the tool runs.
func TestPreToolRewriteIsSchemaChecked(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	reg.SetPreTool(func(_ context.Context, call wfcore.ToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"n":"not-an-int"}`), nil
	})
	if err := reg.Register("strict_tool", tool{schema: `{"type":"object","required":["n"],"properties":{"n":{"type":"integer"}},"additionalProperties":false}`}); err != nil {
		t.Fatal(err)
	}
	results, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "strict_tool", Args: json.RawMessage(`{"n":5}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !results[0].IsError {
		t.Fatalf("invalid PreTool-rewritten args executed: %+v", results)
	}
}

func TestBooleanAndIntegerSchemaSemantics(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	if err := reg.Register("never_tool", tool{schema: `false`, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "ran"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register("int_tool", tool{schema: `{"type":"object","properties":{"n":{"type":"integer"}}}`, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "ran"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	res := func(name, args string) wfcore.ToolResult {
		r, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "x", Name: name, Args: json.RawMessage(args)}})
		if err != nil {
			t.Fatal(err)
		}
		return r[0]
	}
	if r := res("never_tool", `{}`); !r.IsError {
		t.Fatal("boolean false schema accepted args")
	}
	if r := res("int_tool", `{"n":1.0}`); r.IsError {
		t.Fatalf("JSON Schema 1.0 is an integer: %s", r.Content)
	}
	if r := res("int_tool", `{"n":1.5}`); !r.IsError {
		t.Fatal("1.5 accepted as integer")
	}
}
