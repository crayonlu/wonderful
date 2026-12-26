package wfrun_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// BF-0501-FRONTEND: with approval.policy enabled and no tty, ApprovalSink
// carries every ticket from the real plugin graph to the frontend; the
// frontend's resolve call drives the tool guard.

type frontAsk struct {
	ticket  uint64
	kind    string
	target  string
	resolve func(bool)
}

func runWithApprovalSink(t *testing.T, dir, sessionID, body string,
	p *wftestkit.FakeProvider) (wfcli.HeadlessResponse, []frontAsk, error) {
	t.Helper()
	sandboxEnv(t, approvalConfig(t, p.BaseURL(), body))
	t.Setenv("WF_APPROVAL_TTY", "0")
	t.Setenv("WF_WORKSPACE", dir)
	asks := make(chan frontAsk, 2)
	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, sessionID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type result struct {
		resp wfcli.HeadlessResponse
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
			Prompt: "write it", SessionID: sessionID, Sink: w,
			ApprovalSink: func(ticket uint64, kind, target string, resolve func(bool)) {
				asks <- frontAsk{ticket: ticket, kind: kind, target: target, resolve: resolve}
			},
		})
		done <- result{resp, err}
	}()
	select {
	case a := <-asks:
		a.resolve(strings.HasSuffix(sessionID, "allow"))
		// Drain any second ask in case the engine retries.
		select {
		case b := <-asks:
			b.resolve(false)
		case <-time.After(200 * time.Millisecond):
		}
		r := <-done
		return r.resp, []frontAsk{a}, r.err
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatalf("ApprovalSink was not called; provider bodies=%d", len(p.Bodies()))
		return wfcli.HeadlessResponse{}, nil, nil
	}
}

func TestRunApprovalSinkAllowsWrite(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "front.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"ok"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	resp, asks, err := runWithApprovalSink(t, dir, "front-allow", "[approval]\nmode = \"ask\"\n", p)
	if err != nil {
		t.Fatal(err)
	}
	if len(asks) != 1 || asks[0].kind != string(wfcore.ActionFsWrite) || asks[0].target != target {
		t.Fatalf("asks = %+v", asks)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "ok" {
		t.Fatalf("file = %q, err=%v", b, err)
	}
}

func TestRunApprovalSinkDeniesWrite(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "front-deny.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"nope"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	_, _, err := runWithApprovalSink(t, dir, "front-deny", "[approval]\nmode = \"ask\"\n", p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("file was written despite deny: %v", err)
	}
	bodies := p.Bodies()
	if len(bodies) < 2 || !strings.Contains(bodies[1], "WF6001") {
		t.Fatalf("denial did not reach the model: %v", bodies)
	}
}
