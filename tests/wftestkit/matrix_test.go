package wftestkit_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfoutput"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// AC-0901-2 / 0901-3 / 0901-4 / 0901-7: one cell per injected fault. Every cell
// must end in a classified outcome and must not panic or hang.
func TestFaultMatrix(t *testing.T) {
	okStep := func() wftestkit.Step {
		return wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 1, Output: 1, Total: 2}))
	}

	t.Run("429_rate_limit_retries_then_ok", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.StatusStep(429, `{"error":{"message":"rate limit","type":"rate_limit_exceeded_error"}}`),
			okStep())
		resetModels(t)
		register(t, "m", p.BaseURL(), message.WireOpenAIChatCompletions)
		req := userRequest(t, "m", message.WireOpenAIChatCompletions)
		req.MaxRetries = 2
		r := collect(provider(), req)
		if r.err != nil {
			t.Fatalf("retry should recover: %v", r.err)
		}
		if r.text != "ok" {
			t.Fatalf("text = %q", r.text)
		}
		if hits := p.Hits(); hits < 2 {
			t.Fatalf("hits = %d, want >= 2", hits)
		}
	})

	t.Run("429_quota_fails_fast", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.StatusStep(429, `{"error":{"message":"quota exceeded for this free model","type":"rate_limit_exceeded_error"}}`),
			okStep())
		resetModels(t)
		register(t, "m", p.BaseURL(), message.WireOpenAIChatCompletions)
		req := userRequest(t, "m", message.WireOpenAIChatCompletions)
		req.MaxRetries = 3
		r := collect(provider(), req)
		if wfcore.CodeOf(r.err) != wfcore.WF2001 {
			t.Fatalf("want WF2001, got %v", r.err)
		}
		if hits := p.Hits(); hits != 1 {
			t.Fatalf("quota must not retry: hits = %d", hits)
		}
	})

	t.Run("503_backoff_then_ok", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.StatusStep(503, `{"error":{"message":"upstream unavailable"}}`),
			okStep())
		resetModels(t)
		register(t, "m", p.BaseURL(), message.WireOpenAIChatCompletions)
		req := userRequest(t, "m", message.WireOpenAIChatCompletions)
		req.MaxRetries = 2
		r := collect(provider(), req)
		if r.err != nil {
			t.Fatalf("retry should recover: %v", r.err)
		}
		if p.Hits() < 2 {
			t.Fatalf("hits = %d, want >= 2", p.Hits())
		}
	})

	t.Run("stream_death_retries_then_ok", func(t *testing.T) {
		full := wftestkit.SSEOpenAIText("recovered", "stop", nil)
		// Cut inside the first event: no delta has been emitted yet, so the
		// request may be retried without duplicating output.
		cut := 20
		dead := wftestkit.TextStep(full)
		dead.CutAfterBytes = &cut
		p := wftestkit.StartFakeProvider(t, dead, okStep())
		resetModels(t)
		register(t, "m", p.BaseURL(), message.WireOpenAIChatCompletions)
		req := userRequest(t, "m", message.WireOpenAIChatCompletions)
		req.MaxRetries = 2
		r := collect(provider(), req)
		if r.err != nil {
			t.Fatalf("stream retry should recover: %v", r.err)
		}
		if r.text != "ok" {
			t.Fatalf("text = %q, want the retried response", r.text)
		}
	})

	t.Run("stream_death_after_output_is_not_replayed", func(t *testing.T) {
		full := wftestkit.SSEOpenAIText("partial", "stop", nil)
		cut := len(full) - 40 // after the text delta, inside the finish event
		dead := wftestkit.TextStep(full)
		dead.CutAfterBytes = &cut
		p := wftestkit.StartFakeProvider(t, dead, okStep())
		resetModels(t)
		register(t, "m", p.BaseURL(), message.WireOpenAIChatCompletions)
		req := userRequest(t, "m", message.WireOpenAIChatCompletions)
		req.MaxRetries = 2
		r := collect(provider(), req)
		if r.err == nil {
			t.Fatal("a stream that dies after output must surface an error")
		}
		if strings.Count(r.text, "partial") > 1 {
			t.Fatalf("text was replayed: %q", r.text)
		}
		if p.Hits() != 1 {
			t.Fatalf("must not re-request after emitting output: hits = %d", p.Hits())
		}
	})

	t.Run("timeout_is_classified", func(t *testing.T) {
		slow := wftestkit.TextStep(wftestkit.SSEOpenAIText("late", "stop", nil))
		delay := 250
		slow.ChunkDelayMS = &delay
		p := wftestkit.StartFakeProvider(t, slow, okStep())
		resetModels(t)
		register(t, "m", p.BaseURL(), message.WireOpenAIChatCompletions)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		defer cancel()
		req := userRequest(t, "m", message.WireOpenAIChatCompletions)
		req.MaxRetries = 0
		s, err := provider().Stream(ctx, req)
		if err == nil {
			for {
				_, ok, err := s.Next()
				if err != nil {
					break
				}
				if !ok {
					t.Fatal("slow stream finished before the deadline")
				}
			}
		}
		if ctx.Err() == nil {
			t.Fatalf("expected the context deadline to fire, got err=%v", err)
		}
	})

	t.Run("invalid_utf8_does_not_panic", func(t *testing.T) {
		bad := "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"\xff\xfe\"},\"finish_reason\":null}]}\n\n"
		p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(bad), okStep())
		resetModels(t)
		register(t, "m", p.BaseURL(), message.WireOpenAIChatCompletions)
		req := userRequest(t, "m", message.WireOpenAIChatCompletions)
		req.MaxRetries = 0
		r := collect(provider(), req)
		if r.err == nil && r.text == "" {
			t.Fatal("invalid frame produced neither text nor an error")
		}
	})

	t.Run("truncated_tool_args_yield_error_result", func(t *testing.T) {
		reg := wftool.New(wftool.Options{})
		if err := reg.Register("echo", echoTool{}); err != nil {
			t.Fatal(err)
		}
		res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
			{ID: "c1", Name: "echo", Args: json.RawMessage(`{"text":`), Index: 0},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !res[0].IsError {
			t.Fatalf("truncated args must yield an error result: %+v", res[0])
		}
		if !strings.HasPrefix(res[0].Content, string(wfcore.WF3001)) {
			t.Fatalf("code = %q, want WF3001", res[0].Content)
		}
	})

	t.Run("tool_panic_yields_error_result", func(t *testing.T) {
		reg := wftool.New(wftool.Options{})
		if err := reg.Register("boom", panicTool{}); err != nil {
			t.Fatal(err)
		}
		res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
			{ID: "c1", Name: "boom", Args: json.RawMessage(`{}`), Index: 0},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !res[0].IsError || !strings.HasPrefix(res[0].Content, string(wfcore.WF3004)) {
			t.Fatalf("panic must be a WF3004 result: %+v", res[0])
		}
	})

	t.Run("disk_full_degrades_without_panic", func(t *testing.T) {
		dir := t.TempDir()
		blocker := filepath.Join(dir, "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := wfoutput.DefaultConfig()
		cfg.SpillDir = blocker
		cfg.MaxInlineBytes = 256
		cfg.HeadBytes = 64
		cfg.DenoiseMinBytes = 64
		svc := wfoutput.NewService(cfg)
		out := svc.Shape(context.Background(), "tool", variedLines(400))
		if len(out.ModelText) > cfg.MaxInlineBytes {
			t.Fatalf("degraded view %d bytes over budget", len(out.ModelText))
		}
		if out.Spill != nil {
			t.Fatalf("spill should have failed, got %+v", out.Spill)
		}
		if !strings.Contains(out.ModelText, "WF3902") {
			t.Fatalf("degraded view must report the spill failure: %q", out.ModelText)
		}
	})
}

func variedLines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d with distinct content\n", i)
	}
	return b.String()
}

type echoTool struct{}

func (echoTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`)
}
func (echoTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelSafe }
func (echoTool) RequiresCapability() wfcore.CapabilityMask            { return 0 }
func (echoTool) IsReadOnly() bool                                     { return true }
func (echoTool) RequiresUserInteraction() bool                        { return false }
func (echoTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Content: "ok"}, nil
}

type panicTool struct{}

func (panicTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (panicTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (panicTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (panicTool) IsReadOnly() bool                          { return true }
func (panicTool) RequiresUserInteraction() bool             { return false }
func (panicTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	panic("boom")
}
