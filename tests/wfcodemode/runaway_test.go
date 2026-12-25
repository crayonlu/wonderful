package wfcodemode_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcodemode"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

type echoStub struct {
	calls *atomic.Int32
}

func (echoStub) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (echoStub) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (echoStub) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (echoStub) IsReadOnly() bool                          { return true }
func (echoStub) RequiresUserInteraction() bool             { return false }
func (s echoStub) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	_ = s.calls.Add(1)
	return &wfcore.ToolResult{Content: "ok"}, nil
}

func TestInfiniteScriptInterruptedAtTimeout(t *testing.T) {
	start := time.Now()
	res := wfcodemode.Run(context.Background(), wfcodemode.Options{Timeout: 200 * time.Millisecond}, `for(;;){}`)
	if time.Since(start) > 5*time.Second {
		t.Fatalf("infinite loop was not interrupted promptly: %v", time.Since(start))
	}
	if res.Err == nil || !strings.Contains(res.Err.Error(), "WF3101") {
		t.Fatalf("expected WF3101 timeout error, got %v", res.Err)
	}
}

func TestToolCallingLoopStopsAfterInterrupt(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	var calls atomic.Int32
	if err := reg.Register("echo", echoStub{calls: &calls}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res := wfcodemode.Run(context.Background(), wfcodemode.Options{
		Registry: reg, Timeout: 300 * time.Millisecond,
	}, `while (true) { tools.echo({}); }`)
	if time.Since(start) > 5*time.Second {
		t.Fatalf("tool loop not interrupted: %v", time.Since(start))
	}
	if res.Err == nil {
		t.Fatal("expected error from interrupted loop")
	}
	after := calls.Load()
	time.Sleep(200 * time.Millisecond)
	if now := calls.Load(); now != after {
		t.Fatalf("nested tool calls continued after script returned: %d -> %d", after, now)
	}
}
