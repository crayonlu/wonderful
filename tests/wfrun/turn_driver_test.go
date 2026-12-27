package wfrun_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func driverConfig(t *testing.T, baseURL string) string {
	return scopeConfig(t, baseURL, "\n[approval]\nmode = \"yolo\"\n")
}

func TestRuntimeStateTransitions(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)))
	cfg := driverConfig(t, p.BaseURL())
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	drv, err := wfrun.OpenRuntime(context.Background(), wfcli.HeadlessRequest{SessionID: "rt-state", Model: "fake/model", MaxTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	if drv.State() != wfrun.RuntimeIdle {
		t.Fatalf("initial state = %s", drv.State())
	}
	_ = drv.Close()
	if drv.State() != wfrun.RuntimeClosed {
		t.Fatalf("closed state = %s", drv.State())
	}
}

func TestRuntimeReusesGraphAcrossThreeTurns(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("answer-one", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("answer-two", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("answer-three", "stop", nil)),
	)
	cfg := driverConfig(t, p.BaseURL())
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, ws)
	drv, err := wfrun.OpenRuntime(ctx, wfcli.HeadlessRequest{SessionID: "rt-3turn", Model: "fake/model", MaxTurns: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()

	for i, q := range []string{"q-one-unique", "q-two-unique", "q-three-unique"} {
		if drv.State() != wfrun.RuntimeIdle {
			t.Fatalf("turn %d pre-state = %s, want idle", i, drv.State())
		}
		if _, err := drv.SubmitPrompt(context.Background(), q, nil); err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
		if drv.State() != wfrun.RuntimeIdle {
			t.Fatalf("turn %d post-state = %s, want idle", i, drv.State())
		}
	}
	bodies := p.Bodies()
	if len(bodies) != 3 {
		t.Fatalf("provider got %d requests, want 3", len(bodies))
	}
	if !strings.Contains(bodies[1], "answer-one") || !strings.Contains(bodies[1], "q-one-unique") {
		t.Fatal("turn 2 request missing turn 1 history")
	}
	if !strings.Contains(bodies[2], "answer-two") || !strings.Contains(bodies[2], "q-two-unique") {
		t.Fatal("turn 3 request missing turn 2 history")
	}
	if drv.ChainID() != "session-rt-3turn" {
		t.Fatalf("ChainID = %q, want session-rt-3turn", drv.ChainID())
	}
}

func TestRuntimeSteerReachesNextRequest(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "run_shell", `{"command":"sleep 0.4"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("after-steer", "stop", nil)),
	)
	cfg := driverConfig(t, p.BaseURL())
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	drv, err := wfrun.OpenRuntime(ctx, wfcli.HeadlessRequest{SessionID: "rt-steer", Model: "fake/model", MaxTurns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()
	chain := drv.ChainID()

	done := make(chan error, 1)
	go func() {
		_, err := drv.SubmitPrompt(context.Background(), "start work", nil)
		done <- err
	}()
	// Queue steer before the tool batch finishes so the next LLM request sees it.
	deadline := time.Now().Add(5 * time.Second)
	for p.Hits() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if err := drv.Steer(context.Background(), "STEER_MARKER_ZH"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if drv.ChainID() != chain {
		t.Fatalf("ChainID changed: %s -> %s", chain, drv.ChainID())
	}
	bodies := p.Bodies()
	if len(bodies) < 2 || !strings.Contains(bodies[1], "STEER_MARKER_ZH") {
		t.Fatalf("steer text not found: bodies[0]=%s\nbodies[1]=%s", bodies[0], bodies[1])
	}
}

func TestRuntimeInterruptLeavesIdle(t *testing.T) {
	slow := wftestkit.TextStep(wftestkit.SSEOpenAITextChunks([]string{"chunk-a ", "chunk-b ", "chunk-c "}, "stop", nil))
	delay := 400
	slow.ChunkDelayMS = &delay
	p := wftestkit.StartFakeProvider(t, slow)
	cfg := driverConfig(t, p.BaseURL())
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	drv, err := wfrun.OpenRuntime(ctx, wfcli.HeadlessRequest{SessionID: "rt-int", Model: "fake/model", MaxTurns: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()

	type res struct {
		resp wfcli.HeadlessResponse
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		r, e := drv.SubmitPrompt(context.Background(), "write a long essay", nil)
		ch <- res{r, e}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for drv.State() != wfrun.RuntimeRunning && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // let first SSE chunk arrive
	if err := drv.Interrupt(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-ch:
		if r.err != nil && wfcore.CodeOf(r.err) != "WF9000" {
			// Cancellation surfacing as an error is still acceptable only if interrupted.
			t.Logf("interrupt returned err: %v (exit=%s)", r.err, r.resp.Exit)
		}
		if r.resp.Exit != wfcore.ExitInterrupted && wfcore.ExitKind(r.resp.Exit) != wfcore.ExitInterrupted {
			t.Fatalf("exit = %s (err=%v), want interrupted", r.resp.Exit, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not stop after Interrupt")
	}
	if drv.State() != wfrun.RuntimeIdle {
		t.Fatalf("post-interrupt state = %s, want idle", drv.State())
	}
	if drv.ChainID() != "session-rt-int" {
		t.Fatalf("ChainID changed: %s", drv.ChainID())
	}
}

func TestRuntimeBacksControlTurnAndCompactSeams(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)))
	cfg := driverConfig(t, p.BaseURL())
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	drv, err := wfrun.OpenRuntime(ctx, wfcli.HeadlessRequest{SessionID: "rt-ctl", Model: "fake/model", MaxTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()
	cx := &wfcontrol.ControlCtx{}
	drv.BindControlSeams(cx)

	if _, err := wfcontrol.Dispatch(ctx, "turn.steer", json.RawMessage(`{"text":"s1"}`), cx); err != nil {
		t.Fatalf("turn.steer failed: %v", err)
	}
	if _, err := wfcontrol.Dispatch(ctx, "turn.follow_up", json.RawMessage(`{"text":"f1"}`), cx); err != nil {
		t.Fatalf("turn.follow_up failed: %v", err)
	}
	if _, err := wfcontrol.Dispatch(ctx, "turn.interrupt", json.RawMessage(`{"reason":"test"}`), cx); err != nil {
		t.Fatalf("turn.interrupt failed: %v", err)
	}
	if _, err := wfcontrol.Dispatch(ctx, "context.compact", json.RawMessage(`{}`), cx); err != nil {
		t.Fatalf("context.compact failed: %v", err)
	}
}

func TestRuntimePromptQueueSerializes(t *testing.T) {
	var active atomic.Int32
	var maxSeen atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		for {
			m := maxSeen.Load()
			if n <= m || maxSeen.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(60 * time.Millisecond)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, wftestkit.SSEOpenAIText("done", "stop", nil))
		active.Add(-1)
	}))
	t.Cleanup(srv.Close)
	cfg := driverConfig(t, srv.URL)
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	drv, err := wfrun.OpenRuntime(ctx, wfcli.HeadlessRequest{SessionID: "rt-queue", Model: "fake/model", MaxTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = drv.SubmitPrompt(context.Background(), "serial test", nil)
		}()
	}
	wg.Wait()
	if got := maxSeen.Load(); got != 1 {
		t.Fatalf("concurrent prompts overlapped in provider: max concurrent = %d, want 1", got)
	}
}

func TestRuntimeCloseDuringPromptIsIdempotent(t *testing.T) {
	slow := wftestkit.TextStep(wftestkit.SSEOpenAITextChunks([]string{"a", "b", "c"}, "stop", nil))
	delay := 300
	slow.ChunkDelayMS = &delay
	p := wftestkit.StartFakeProvider(t, slow)
	cfg := driverConfig(t, p.BaseURL())
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	drv, err := wfrun.OpenRuntime(ctx, wfcli.HeadlessRequest{SessionID: "rt-close", Model: "fake/model", MaxTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = drv.SubmitPrompt(context.Background(), "long", nil)
	}()
	time.Sleep(120 * time.Millisecond)
	done := make(chan struct{})
	go func() {
		_ = drv.Close()
		_ = drv.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not complete")
	}
	if drv.State() != wfrun.RuntimeClosed {
		t.Fatalf("state = %s, want closed", drv.State())
	}
	if _, err := drv.SubmitPrompt(context.Background(), "after close", nil); err == nil {
		t.Fatal("SubmitPrompt after Close should fail")
	}
}
