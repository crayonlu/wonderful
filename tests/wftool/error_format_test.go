package wftool_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

func TestGuardDeniedErrorDoesNotDuplicateCodePrefix(t *testing.T) {
	r := wftool.New(wftool.Options{})
	r.SetWriteGuard(func(context.Context, wfcore.ToolCall, wfcore.Tool) error {
		return &wfcore.WFError{
			Code: wfcore.WF6001, Op: "approval_denied",
			Msg:  "denied fs_write /tmp/x: the operator denied the action",
			Hint: "adjust approval policy",
		}
	})
	_ = r.Register("write_file", okTool(pathSchema))
	res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "c1", Name: "write_file", Args: json.RawMessage(`{"path":"x"}`), Index: 0,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].IsError {
		t.Fatalf("expected one error tool result, got %+v", res)
	}
	got := res[0].Content
	if strings.Contains(got, "WF6001: WF6001") || strings.Count(got, "WF6001") != 1 {
		t.Fatalf("WF code duplicated in tool error content: %q", got)
	}
	if !strings.HasPrefix(got, "WF6001: ") {
		t.Fatalf("expected canonical WF code prefix, got %q", got)
	}
}
