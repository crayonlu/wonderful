package wftool_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

const editSchema = `{
  "type":"object",
  "properties":{
    "path":{"type":"string"},
    "oldText":{"type":"string"},
    "newText":{"type":"string"}
  },
  "required":["path"],
  "additionalProperties":false
}`

func TestEditOldStringAliasAccepted(t *testing.T) {
	r := wftool.New(wftool.Options{})
	var got json.RawMessage
	if err := r.Register("edit", tool{schema: editSchema, fn: func(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
		got = append(json.RawMessage(nil), args...)
		return &wfcore.ToolResult{Content: "applied 1 edit(s)"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "edit",
		Args: json.RawMessage(`{"path":"a.go","old_string":"foo","new_string":"bar"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].IsError {
		t.Fatalf("old_string alias rejected: %s", res[0].Content)
	}
	if !strings.Contains(string(got), `"oldText":"foo"`) || !strings.Contains(string(got), `"newText":"bar"`) {
		t.Fatalf("aliased args = %s", got)
	}
}

func TestReadFilePathAliasAccepted(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("read", okTool(pathSchema)); err != nil {
		t.Fatal(err)
	}
	res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "read", Args: json.RawMessage(`{"file_path":"a.go"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].IsError {
		t.Fatalf("file_path alias rejected: %s", res[0].Content)
	}
}

func TestSchemaErrorNamesExpectedFields(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("edit", okTool(editSchema)); err != nil {
		t.Fatal(err)
	}
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "edit", Args: json.RawMessage(`{}`),
	}})
	if !res[0].IsError || !strings.Contains(res[0].Content, "WF3001") {
		t.Fatalf("schema result = %+v", res[0])
	}
	if !strings.Contains(res[0].Content, "path") {
		t.Fatalf("schema error missing field hint: %s", res[0].Content)
	}
}

func TestEditMismatchHintMentionsLineNumbers(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("edit", tool{schema: editSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: "WF3205: oldText not found in a.go (hint: re-read the file and use the exact text)"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "edit", Args: json.RawMessage(`{"path":"a.go","oldText":"nope","newText":"x"}`),
	}})
	if !res[0].IsError {
		t.Fatal("expected edit mismatch error")
	}
	if !strings.Contains(res[0].Content, "line-number") {
		t.Fatalf("mismatch hint missing line-number guidance: %s", res[0].Content)
	}
}

func TestMissingFileHintSuggestsListDir(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("read", tool{schema: pathSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: "WF3207: file not found: missing.go"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "read", Args: json.RawMessage(`{"path":"missing.go"}`),
	}})
	if !strings.Contains(res[0].Content, "list_dir") && !strings.Contains(res[0].Content, "glob") {
		t.Fatalf("missing-file hint = %s", res[0].Content)
	}
}

func TestEmptyGrepAndListDirAreExplicit(t *testing.T) {
	r := wftool.New(wftool.Options{})
	empty := tool{schema: pathSchema, readOnly: true, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: ""}, nil
	}}
	if err := r.Register("grep", empty); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("list_dir", empty); err != nil {
		t.Fatal(err)
	}
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "grep", Args: json.RawMessage(`{"path":"."}`), Index: 0},
		{ID: "c2", Name: "list_dir", Args: json.RawMessage(`{"path":"nope"}`), Index: 1},
	})
	if res[0].Content != "(no matches)" {
		t.Fatalf("empty grep = %q", res[0].Content)
	}
	if !strings.Contains(res[1].Content, "does not exist") {
		t.Fatalf("empty list_dir = %q", res[1].Content)
	}
}
