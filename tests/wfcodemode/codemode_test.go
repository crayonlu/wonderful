package wfcodemode_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcodemode"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// echoTool is a tiny tool the scripts call.
type echoTool struct{ calls *int }

func (echoTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"v":{"type":"string"}},"additionalProperties":false}`)
}
func (echoTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (echoTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (echoTool) IsReadOnly() bool                          { return true }
func (echoTool) RequiresUserInteraction() bool             { return false }
func (t echoTool) Invoke(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	*t.calls++
	return &wfcore.ToolResult{Content: `{"got":` + string(args) + `}`}, nil
}

func registryWith(t *testing.T, tool wfcore.Tool, name string) *wftool.Registry {
	t.Helper()
	r := wftool.New(wftool.Options{})
	if err := r.Register(name, tool); err != nil {
		t.Fatal(err)
	}
	return r
}

// A script's nested calls run through the registry and only its output and
// return value reach the caller.
func TestNestedCallsProduceOneOutput(t *testing.T) {
	var calls int
	reg := registryWith(t, echoTool{calls: &calls}, "echo")
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 5 * time.Second}
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"code":"const a = tools.echo({v:'one'}); const b = tools.echo({v:'two'}); text('both done'); return [a,b];"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool error: %s", res.Content)
	}
	if calls != 2 {
		t.Fatalf("nested calls = %d, want 2", calls)
	}
	if !strings.Contains(res.Content, "both done") {
		t.Fatalf("output missing text(): %q", res.Content)
	}
	if !strings.Contains(res.Content, `"got"`) {
		t.Fatalf("return value missing: %q", res.Content)
	}
}

// The tool is not callable from inside itself, so a script cannot recurse.
func TestCodemodeCannotRecurse(t *testing.T) {
	var calls int
	reg := registryWith(t, echoTool{calls: &calls}, "echo")
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 2 * time.Second}
	res, _ := tool.Invoke(context.Background(), json.RawMessage(`{"code":"return typeof tools.codemode;"}`))
	if !strings.Contains(res.Content, "undefined") {
		t.Fatalf("codemode should be undefined inside a script: %q", res.Content)
	}
}

// An infinite loop is interrupted at the deadline instead of hanging the run.
func TestTimeoutInterruptsScript(t *testing.T) {
	var calls int
	reg := registryWith(t, echoTool{calls: &calls}, "echo")
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 150 * time.Millisecond}
	start := time.Now()
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"code":"while(true){}"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected an error result for a timed-out script")
	}
	if !strings.Contains(res.Content, "WF3101") {
		t.Fatalf("content = %q", res.Content)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("timeout took %v", d)
	}
}

// A failing nested tool surfaces as a script error, not a silent success.
func TestNestedToolErrorSurfaces(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	// Not registered: the script will fail on an unknown name.
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 2 * time.Second}
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"code":"return tools.nope({});"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("expected an error, got %q", res.Content)
	}
}

// exit() stops the script and keeps what was already produced.
func TestExitStopsEarly(t *testing.T) {
	var calls int
	reg := registryWith(t, echoTool{calls: &calls}, "echo")
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 2 * time.Second}
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"code":"text('kept'); exit(); throw new Error('unreachable');"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("exit should be success: %q", res.Content)
	}
	if !strings.Contains(res.Content, "kept") {
		t.Fatalf("content = %q", res.Content)
	}
}

// The environment exposes no ambient I/O: fetch, process and require are absent.
func TestNoAmbientCapabilities(t *testing.T) {
	var calls int
	reg := registryWith(t, echoTool{calls: &calls}, "echo")
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 2 * time.Second}
	for _, name := range []string{"fetch", "process", "require", "setTimeout"} {
		res, _ := tool.Invoke(context.Background(), json.RawMessage(`{"code":"return typeof `+name+`;"}`))
		if !strings.Contains(res.Content, "undefined") {
			t.Fatalf("%s should be undefined, got %q", name, res.Content)
		}
	}
}

// The JS identifier alias makes a dashed tool name callable as tools.my_tool.
func TestDashedToolAlias(t *testing.T) {
	var calls int
	reg := registryWith(t, echoTool{calls: &calls}, "my-tool")
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 2 * time.Second}
	res, _ := tool.Invoke(context.Background(), json.RawMessage(`{"code":"return tools.my_tool({v:'x'});"}`))
	if res.IsError {
		t.Fatalf("alias call failed: %q", res.Content)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
}

// Overhead of one script that makes ten nested calls, i.e. the saving against
// ten separate model round-trips.
func BenchmarkCodemodeTenNestedCalls(b *testing.B) {
	reg := wftool.New(wftool.Options{})
	calls := 0
	if err := reg.Register("echo", echoTool{calls: &calls}); err != nil {
		b.Fatal(err)
	}
	tool := &wfcodemode.Tool{Registry: func() wfcore.ToolRegistry { return reg }, Timeout: 5 * time.Second}
	args := json.RawMessage(`{"code":"let s=0; for(let i=0;i<10;i++){ tools.echo({v:'x'}); s++; } return s;"}`)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := tool.Invoke(context.Background(), args)
		if err != nil || res.IsError {
			b.Fatalf("invoke: %v %v", err, res)
		}
	}
}
