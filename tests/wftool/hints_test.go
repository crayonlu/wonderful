package wftool_test

import (
	"context"
	"encoding/json"
	"errors"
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
    "newText":{"type":"string"},
    "edits":{"type":"array","items":{"type":"object","properties":{"oldText":{"type":"string"},"newText":{"type":"string"},"replaceAll":{"type":"boolean"}},"required":["oldText","newText"],"additionalProperties":false}}
  },
  "required":["path"],
  "additionalProperties":false
}`

const readSchema = `{
  "type":"object",
  "properties":{
    "path":{"type":"string"},
    "offset":{"type":"integer","minimum":1},
    "limit":{"type":"integer","minimum":1}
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
		Args: json.RawMessage(`{"path":"a.go","old_string":"a < b","new_string":"c > d"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].IsError {
		t.Fatalf("old_string alias rejected: %s", res[0].Content)
	}
	if !strings.Contains(string(got), `"oldText":"a < b"`) || !strings.Contains(string(got), `"newText":"c > d"`) {
		t.Fatalf("aliased args = %s", got)
	}
}

func TestEditTopLevelReplaceAllNormalizedToEdits(t *testing.T) {
	r := wftool.New(wftool.Options{})
	var got json.RawMessage
	if err := r.Register("edit", tool{schema: editSchema, fn: func(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
		got = append(json.RawMessage(nil), args...)
		return &wfcore.ToolResult{Content: "applied 2 edit(s)"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"path":"a.go","old_string":"foo","new_string":"bar","replace_all":true}`,
		`{"path":"a.go","oldText":"foo","newText":"bar","replaceAll":true}`,
	} {
		got = nil
		res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
			ID: "c1", Name: "edit", Args: json.RawMessage(raw),
		}})
		if err != nil {
			t.Fatal(err)
		}
		if res[0].IsError {
			t.Fatalf("args %s rejected: %s", raw, res[0].Content)
		}
		var parsed struct {
			Path  string `json:"path"`
			Edits []struct {
				OldText    string `json:"oldText"`
				NewText    string `json:"newText"`
				ReplaceAll bool   `json:"replaceAll"`
			} `json:"edits"`
		}
		if err := json.Unmarshal(got, &parsed); err != nil {
			t.Fatalf("unmarshal %s: %v", got, err)
		}
		if parsed.Path != "a.go" || len(parsed.Edits) != 1 || parsed.Edits[0].OldText != "foo" || parsed.Edits[0].NewText != "bar" || !parsed.Edits[0].ReplaceAll {
			t.Fatalf("unexpected normalized edits: %s", got)
		}
	}
}

func TestReadFilePathAliasAndConflictHandling(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("read", okTool(readSchema)); err != nil {
		t.Fatal(err)
	}
	// Single alias accepted.
	res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "read", Args: json.RawMessage(`{"file_path":"a.go"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].IsError {
		t.Fatalf("file_path alias rejected: %s", res[0].Content)
	}
	// Canonical + identical alias deduplicated safely.
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c2", Name: "read", Args: json.RawMessage(`{"path":"a.go","file_path":"a.go"}`),
	}})
	if res[0].IsError {
		t.Fatalf("identical canonical+alias rejected: %s", res[0].Content)
	}
	// Conflicting canonical + alias must not silently drop one path.
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c3", Name: "read", Args: json.RawMessage(`{"path":"a.go","file_path":"b.go"}`),
	}})
	if !res[0].IsError || !strings.Contains(res[0].Content, "WF3001") {
		t.Fatalf("conflicting path+file_path should fail validation: %+v", res[0])
	}
}

func TestSchemaErrorConciseAndDeterministic(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("edit", okTool(editSchema)); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("read", okTool(readSchema)); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("never", okTool(`false`)); err != nil {
		t.Fatal(err)
	}

	// Missing required root field: deterministic field order, no URL boilerplate, no duplicate Missing:.
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "edit", Args: json.RawMessage(`{}`),
	}})
	if !res[0].IsError || !strings.Contains(res[0].Content, "WF3001") {
		t.Fatalf("schema result = %+v", res[0])
	}
	wantFields := "Expected fields: path, edits, newText, oldText"
	if !strings.Contains(res[0].Content, wantFields) {
		t.Fatalf("expected deterministic fields %q, got: %s", wantFields, res[0].Content)
	}
	for _, unwanted := range []string{"https://wf.local", "Missing:", "Re-issue"} {
		if strings.Contains(res[0].Content, unwanted) {
			t.Fatalf("schema error contains redundant/noisy text %q: %s", unwanted, res[0].Content)
		}
	}

	// Value constraint on a valid key: no unrelated Expected fields or field-name lecture.
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c2", Name: "read", Args: json.RawMessage(`{"path":"a.go","offset":0}`),
	}})
	if !res[0].IsError || strings.Contains(res[0].Content, "Expected fields:") {
		t.Fatalf("value error should not list Expected fields: %s", res[0].Content)
	}

	// Nested property error: must not list top-level fields.
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c3", Name: "edit", Args: json.RawMessage(`{"path":"a.go","edits":[{"oldText":"a","newText":"b","bogus":1}]}`),
	}})
	if !res[0].IsError || strings.Contains(res[0].Content, "Expected fields:") {
		t.Fatalf("nested error should not list top-level fields: %s", res[0].Content)
	}

	// Boolean false schema: no nonsensical field-name suffix.
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c4", Name: "never", Args: json.RawMessage(`{}`),
	}})
	if !res[0].IsError || strings.Contains(res[0].Content, "field names") {
		t.Fatalf("false schema error misleading: %s", res[0].Content)
	}

	// Schema error mentioning "not found" must not trigger a file-not-found or edit hint.
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c5", Name: "read", Args: json.RawMessage(`{"path":"a.go","file not found":1}`),
	}})
	if !res[0].IsError || strings.Contains(res[0].Content, "Hint:") {
		t.Fatalf("WF3001 schema error got misleading tool hint: %s", res[0].Content)
	}
}

func TestExistingHintNotDuplicated(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("edit", tool{schema: editSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: "WF3205: oldText not found in a.go (hint: re-read the file and use the exact text)"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("read", tool{schema: readSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: "WF3202: path is outside workspace: /etc/passwd (hint: use a path under /ws)"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "edit", Args: json.RawMessage(`{"path":"a.go","oldText":"nope","newText":"x"}`), Index: 0},
		{ID: "c2", Name: "read", Args: json.RawMessage(`{"path":"/etc/passwd"}`), Index: 1},
	})
	for i, r := range res {
		if !r.IsError {
			t.Fatalf("call %d expected error", i)
		}
		if strings.Contains(r.Content, "\nHint:") {
			t.Fatalf("call %d duplicated existing (hint: ...): %s", i, r.Content)
		}
	}
}

func TestTerseEditMismatchAndAmbiguousHints(t *testing.T) {
	r := wftool.New(wftool.Options{})
	var msg string
	if err := r.Register("edit", tool{schema: editSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: msg}, nil
	}}); err != nil {
		t.Fatal(err)
	}

	msg = "WF3205: oldText not found in a.go"
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "edit", Args: json.RawMessage(`{"path":"a.go","oldText":"nope","newText":"x"}`),
	}})
	if !strings.Contains(res[0].Content, "line-number") {
		t.Fatalf("terse edit mismatch missing line-number hint: %s", res[0].Content)
	}

	msg = "WF3201: oldText matched 3 times; use replaceAll or a longer block"
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c2", Name: "edit", Args: json.RawMessage(`{"path":"a.go","oldText":"dup","newText":"x"}`),
	}})
	if !strings.Contains(res[0].Content, "edits") || !strings.Contains(res[0].Content, "replaceAll") {
		t.Fatalf("ambiguous edit hint should reference edits + replaceAll: %s", res[0].Content)
	}
	if strings.Contains(res[0].Content, "replace_all") {
		t.Fatalf("ambiguous edit hint should not suggest non-schema replace_all: %s", res[0].Content)
	}
}

func TestReadOffsetBeyondEmptyFileHint(t *testing.T) {
	r := wftool.New(wftool.Options{})
	var msg string
	if err := r.Register("read", tool{schema: readSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: msg}, nil
	}}); err != nil {
		t.Fatal(err)
	}

	msg = "WF3207: offset 1 is beyond end of file (0 lines)"
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "read", Args: json.RawMessage(`{"path":"empty.txt"}`),
	}})
	if !strings.Contains(res[0].Content, "empty") || strings.Contains(res[0].Content, "offset=1") {
		t.Fatalf("0-line file offset hint should state empty, not retry offset=1: %s", res[0].Content)
	}

	msg = "WF3207: offset 50 is beyond end of file (10 lines)"
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c2", Name: "read", Args: json.RawMessage(`{"path":"short.txt","offset":50}`),
	}})
	if !strings.Contains(res[0].Content, "offset=1") {
		t.Fatalf("non-empty file offset hint = %s", res[0].Content)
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

func TestHintsScopedByToolAndNotOnDenials(t *testing.T) {
	const shellSchema = `{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}`
	var shellOut string
	r := wftool.New(wftool.Options{})
	if err := r.Register("run_shell", tool{schema: shellSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: shellOut}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("web_fetch", tool{schema: pathSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{IsError: true, Content: "WF3805: request timed out"}, nil
	}}); err != nil {
		t.Fatal(err)
	}

	// Non-zero shell exit containing text that looks like edit/fs/timeout errors must not get misleading hints.
	for _, out := range []string{
		"WF3301: exit 1\nFAIL: matched 2 times",
		"WF3301: exit 1\nssh: permission denied (publickey)",
		"WF3301: exit 1\ncat: /usr/local/bin/foo: No such file or directory",
		"WF3301: exit 1\nFAIL: http test timed out",
	} {
		shellOut = out
		res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
			ID: "s1", Name: "run_shell", Args: json.RawMessage(`{"command":"test"}`),
		}})
		if res[0].Content != out {
			t.Fatalf("shell output %q got unexpected hint: %q", out, res[0].Content)
		}
	}

	// Genuine shell timeout (WF3302) gets a shell-accurate hint (not path/pattern/limit).
	shellOut = "WF3302: timed out after 30s\npartial"
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "s2", Name: "run_shell", Args: json.RawMessage(`{"command":"sleep 60"}`),
	}})
	if !strings.Contains(res[0].Content, "timeout_s") || strings.Contains(res[0].Content, "pattern") {
		t.Fatalf("shell timeout hint = %q", res[0].Content)
	}

	// Non-search tool timeout must not suggest search-only path/pattern/limit fields.
	res, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "w1", Name: "web_fetch", Args: json.RawMessage(`{"path":"https://example.com"}`),
	}})
	if strings.Contains(res[0].Content, "pattern") || strings.Contains(res[0].Content, "Hint:") {
		t.Fatalf("web_fetch timeout got unrelated hint: %q", res[0].Content)
	}

	// Policy denial containing "permission denied" must not get a filesystem hint.
	deniedReg := wftool.New(wftool.Options{PreExecute: func(context.Context, wfcore.ToolCall) error {
		return errors.New("permission denied by approval policy")
	}})
	_ = deniedReg.Register("read", okTool(readSchema))
	res, _ = deniedReg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "d1", Name: "read", Args: json.RawMessage(`{"path":"a.go"}`),
	}})
	if strings.Contains(res[0].Content, "Hint:") {
		t.Fatalf("PreExecute denial got filesystem hint: %q", res[0].Content)
	}
}

func TestEmptyResultsAndWhitespacePreserved(t *testing.T) {
	r := wftool.New(wftool.Options{})
	mk := func(out string) tool {
		return tool{schema: pathSchema, readOnly: true, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
			return &wfcore.ToolResult{Content: out}, nil
		}}
	}
	_ = r.Register("grep", mk(""))
	_ = r.Register("glob", mk(""))
	_ = r.Register("filename_search", mk("\n"))
	_ = r.Register("list_dir", mk(""))
	_ = r.Register("read", mk(""))

	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "grep", Args: json.RawMessage(`{"path":"."}`), Index: 0},
		{ID: "c2", Name: "glob", Args: json.RawMessage(`{"path":"."}`), Index: 1},
		{ID: "c3", Name: "filename_search", Args: json.RawMessage(`{"path":"."}`), Index: 2},
		{ID: "c4", Name: "list_dir", Args: json.RawMessage(`{"path":"nope"}`), Index: 3},
		{ID: "c5", Name: "read", Args: json.RawMessage(`{"path":"empty.txt"}`), Index: 4},
	})
	if res[0].Content != "(no matches)" || res[1].Content != "(no matches)" || res[2].Content != "(no matches)" {
		t.Fatalf("empty search outputs = %q, %q, %q", res[0].Content, res[1].Content, res[2].Content)
	}
	if !strings.Contains(res[3].Content, "does not exist") {
		t.Fatalf("empty list_dir = %q", res[3].Content)
	}
	if res[4].Content != "(file is empty)" {
		t.Fatalf("empty read = %q", res[4].Content)
	}

	// Non-empty whitespace output must be preserved verbatim, not replaced with an empty placeholder.
	wsReg := wftool.New(wftool.Options{})
	_ = wsReg.Register("read", mk("   \n"))
	_ = wsReg.Register("list_dir", mk(" \n"))
	wsRes, _ := wsReg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "w1", Name: "read", Args: json.RawMessage(`{"path":"spaces.txt"}`), Index: 0},
		{ID: "w2", Name: "list_dir", Args: json.RawMessage(`{"path":"."}`), Index: 1},
	})
	if wsRes[0].Content != "   \n" || wsRes[1].Content != " \n" {
		t.Fatalf("whitespace tool data overwritten: %q, %q", wsRes[0].Content, wsRes[1].Content)
	}
}
