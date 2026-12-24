package wftool_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wftool"
)

type tool struct {
	schema      string
	safety      wfcore.ParallelSafety
	fn          func(context.Context, json.RawMessage) (*wfcore.ToolResult, error)
	readOnly    bool
	interactive bool
}

func (t tool) Schema() json.RawMessage { return json.RawMessage(t.schema) }
func (t tool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	if t.safety == wfcore.ParallelUnsafe {
		return wfcore.ParallelUnsafe
	}
	return wfcore.ParallelSafe
}
func (t tool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (t tool) IsReadOnly() bool                          { return t.readOnly }
func (t tool) RequiresUserInteraction() bool             { return t.interactive }
func (t tool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	return t.fn(ctx, args)
}

const pathSchema = `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`

func okTool(schema string) tool {
	return tool{schema: schema, readOnly: true, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "ok"}, nil
	}}
}

func TestRegistryImplementsToolRegistry(t *testing.T) {
	var _ wfcore.ToolRegistry = (*wftool.Registry)(nil)
}

func TestToolSchemaJsonSchemaValid(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("bad", tool{schema: `{"type":"not-a-type"}`, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) { return &wfcore.ToolResult{}, nil }}); wfcore.CodeOf(err) != wfcore.WF3001 {
		t.Fatalf("want WF3001 for invalid schema, got %v", err)
	}
	if err := r.Register("read_file", okTool(pathSchema)); err != nil {
		t.Fatal(err)
	}
	results, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "read_file", Args: json.RawMessage(`{}`), Index: 0}})
	if err != nil {
		t.Fatal(err)
	}
	if !results[0].IsError || !strings.Contains(results[0].Content, "WF3001") {
		t.Fatalf("invalid args result = %+v", results[0])
	}
}

func TestUnknownToolTypoSuggestion(t *testing.T) {
	r := wftool.New(wftool.Options{})
	if err := r.Register("read_file", okTool(pathSchema)); err != nil {
		t.Fatal(err)
	}
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "reed_file", Args: json.RawMessage(`{"path":"x"}`), Index: 0}})
	if !res[0].IsError || !strings.Contains(res[0].Content, "WF3002") || !strings.Contains(res[0].Content, "read_file") {
		t.Fatalf("typo result = %+v", res[0])
	}
}

func TestResultsReorderedToCallIndex(t *testing.T) {
	r := wftool.New(wftool.Options{MaxParallel: 4})
	slow := tool{schema: pathSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		time.Sleep(40 * time.Millisecond)
		return &wfcore.ToolResult{Content: "slow"}, nil
	}}
	fast := tool{schema: pathSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "fast"}, nil
	}}
	_ = r.Register("slow", slow)
	_ = r.Register("fast", fast)
	res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "slow", Args: json.RawMessage(`{"path":"a"}`), Index: 0},
		{ID: "c2", Name: "fast", Args: json.RawMessage(`{"path":"b"}`), Index: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].ID != "c1" || res[0].Content != "slow" || res[1].ID != "c2" || res[1].Content != "fast" {
		t.Fatalf("order wrong: %+v", res)
	}
}

func TestArgsRepairHookWired(t *testing.T) {
	var repaired bool
	r := wftool.New(wftool.Options{Repair: func(name string, args json.RawMessage) (json.RawMessage, error) {
		repaired = true
		return json.RawMessage(`{"path":"fixed"}`), nil
	}})
	_ = r.Register("read_file", okTool(pathSchema))
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "read_file", Args: json.RawMessage(`{}`), Index: 0}})
	if !repaired || res[0].IsError {
		t.Fatalf("repair not wired: %+v", res[0])
	}
}

func TestDeniedCallStillYieldsResult(t *testing.T) {
	r := wftool.New(wftool.Options{PreExecute: func(context.Context, wfcore.ToolCall) error {
		return errors.New("policy says no")
	}})
	_ = r.Register("read_file", okTool(pathSchema))
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"x"}`), Index: 0}})
	if !res[0].IsError || !strings.Contains(res[0].Content, "WF6001") {
		t.Fatalf("denied result = %+v", res[0])
	}
}

func TestToolPanicYieldsErrorResult(t *testing.T) {
	r := wftool.New(wftool.Options{})
	_ = r.Register("boom", tool{schema: pathSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		panic("boom")
	}})
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "boom", Args: json.RawMessage(`{"path":"x"}`), Index: 0}})
	if !res[0].IsError || !strings.Contains(res[0].Content, "WF3004") {
		t.Fatalf("panic result = %+v", res[0])
	}
}

func TestShapingAndRedaction(t *testing.T) {
	r := wftool.New(wftool.Options{
		Shape: func(_ context.Context, res *wfcore.ToolResult) *wfcore.ToolResult {
			res.Content = "shaped:" + res.Content
			return res
		},
		Redact: func(s string) string { return strings.ReplaceAll(s, "secret", "[redacted]") },
	})
	_ = r.Register("leak", tool{schema: pathSchema, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "secret-value"}, nil
	}})
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "leak", Args: json.RawMessage(`{"path":"x"}`), Index: 0}})
	if res[0].Content != "shaped:[redacted]-value" {
		t.Fatalf("shaping/redaction = %q", res[0].Content)
	}
}

func TestProptestNoOrphanToolCalls(t *testing.T) {
	r := wftool.New(wftool.Options{MaxParallel: 8})
	_ = r.Register("read_file", okTool(pathSchema))
	calls := make([]wfcore.ToolCall, 1000)
	for i := range calls {
		calls[i] = wfcore.ToolCall{ID: messageID(i), Name: "read_file", Args: json.RawMessage(`{"path":"x"}`), Index: i}
	}
	res, err := r.ExecuteBatch(context.Background(), calls)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != len(calls) {
		t.Fatalf("result length %d != %d", len(res), len(calls))
	}
	seen := map[message.ToolCallID]bool{}
	var mu sync.Mutex
	for i, x := range res {
		if x.ID != calls[i].ID || x.IsError {
			t.Fatalf("call %d = %+v", i, x)
		}
		mu.Lock()
		if seen[x.ID] {
			t.Fatalf("duplicate result %v", x.ID)
		}
		seen[x.ID] = true
		mu.Unlock()
	}
}

func messageID(i int) message.ToolCallID { return message.ToolCallID(fmt.Sprintf("c%d", i)) }

func TestToolTimeoutYieldsErrorResult(t *testing.T) {
	r := wftool.New(wftool.Options{ToolTimeout: 20 * time.Millisecond})
	_ = r.Register("slow", tool{schema: pathSchema, fn: func(ctx context.Context, _ json.RawMessage) (*wfcore.ToolResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	res, _ := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "slow", Args: json.RawMessage(`{"path":"x"}`), Index: 0}})
	if !res[0].IsError || !strings.Contains(res[0].Content, "WF3004") {
		t.Fatalf("timeout result = %+v", res[0])
	}
}

func TestTelemetryHook(t *testing.T) {
	var mu sync.Mutex
	var calls int
	r := wftool.New(wftool.Options{Telemetry: func(string, time.Duration, bool) {
		mu.Lock()
		calls++
		mu.Unlock()
	}})
	_ = r.Register("read_file", okTool(pathSchema))
	_, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "read_file", Args: json.RawMessage(`{"path":"x"}`), Index: 0}})
	mu.Lock()
	n := calls
	mu.Unlock()
	if n != 1 {
		t.Fatalf("telemetry calls = %d", n)
	}
}

func TestParallelSafetyFlagConformance(t *testing.T) {
	var mu sync.Mutex
	active, maxActive := 0, 0
	mk := func() tool {
		return tool{schema: pathSchema, safety: wfcore.ParallelUnsafe, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
			mu.Lock()
			active++
			if active > maxActive {
				maxActive = active
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			mu.Lock()
			active--
			mu.Unlock()
			return &wfcore.ToolResult{Content: "ok"}, nil
		}}
	}
	r := wftool.New(wftool.Options{MaxParallel: 4})
	_ = r.Register("a", mk())
	_ = r.Register("b", mk())
	_, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "a", Args: json.RawMessage(`{"path":"x"}`), Index: 0},
		{ID: "c2", Name: "b", Args: json.RawMessage(`{"path":"x"}`), Index: 1},
	})
	if maxActive != 1 {
		t.Fatalf("unsafe tools ran concurrently: max=%d", maxActive)
	}
}

func TestRequiresUserInteractionSerialized(t *testing.T) {
	var mu sync.Mutex
	active, maxActive := 0, 0
	mk := func() tool {
		return tool{schema: pathSchema, safety: wfcore.ParallelSafe, interactive: true, fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
			mu.Lock()
			active++
			if active > maxActive {
				maxActive = active
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			mu.Lock()
			active--
			mu.Unlock()
			return &wfcore.ToolResult{Content: "ok"}, nil
		}}
	}
	r := wftool.New(wftool.Options{MaxParallel: 4})
	_ = r.Register("a", mk())
	_ = r.Register("b", mk())
	_, _ = r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "a", Args: json.RawMessage(`{"path":"x"}`), Index: 0},
		{ID: "c2", Name: "b", Args: json.RawMessage(`{"path":"x"}`), Index: 1},
	})
	if maxActive != 1 {
		t.Fatalf("user-interaction tools ran concurrently: max=%d", maxActive)
	}
}
