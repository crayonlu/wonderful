package wfshell_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfshell"
)

// The shipped run_shell tool must stream output chunks while a long command
// runs, so a build is not a black box. The final result stays complete.
func TestRunShellEmitsProgressFrames(t *testing.T) {
	s := newService(t, wfshell.Config{ForegroundBudget: 10 * time.Second})
	var mu sync.Mutex
	var frames []wfcore.ToolProgress
	sink := func(_ message.Generation, p wfcore.ToolProgress) {
		mu.Lock()
		frames = append(frames, p)
		mu.Unlock()
	}
	ctx := wfcore.WithToolProgress(context.Background(), "c1", 1, sink)

	tool := wfshell.RunShellTool{S: s}
	res, err := tool.Invoke(ctx, json.RawMessage(`{"command":"echo first; sleep 0.4; echo second"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool failed: %s", res.Content)
	}
	mu.Lock()
	got := append([]wfcore.ToolProgress{}, frames...)
	mu.Unlock()
	if len(got) < 2 {
		t.Fatalf("progress frames = %d, want at least 2 (one per write past the throttle)", len(got))
	}
	var all strings.Builder
	for _, f := range got {
		if f.Kind != "output_chunk" {
			t.Fatalf("kind = %q, want output_chunk", f.Kind)
		}
		if f.CallID != "c1" {
			t.Fatalf("call id = %q", f.CallID)
		}
		if m, ok := f.Payload.(map[string]any); ok {
			if s, _ := m["text"].(string); s != "" {
				all.WriteString(s)
			}
		}
	}
	joined := all.String()
	if !strings.Contains(joined, "first") || !strings.Contains(joined, "second") {
		t.Fatalf("streamed text = %q, want both lines", joined)
	}
	if !strings.Contains(res.Content, "first") || !strings.Contains(res.Content, "second") {
		t.Fatalf("final content = %q, want both lines", res.Content)
	}
}

// Without a sink the tool still works: progress is optional.
func TestRunShellWithoutSinkStillRuns(t *testing.T) {
	s := newService(t, wfshell.Config{ForegroundBudget: 10 * time.Second})
	tool := wfshell.RunShellTool{S: s}
	res, err := tool.Invoke(context.Background(), json.RawMessage(`{"command":"echo ok"}`))
	if err != nil || res.IsError || !strings.Contains(res.Content, "ok") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}
