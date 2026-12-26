package wfapproval_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfapproval"
	"github.com/crayonlu/wonderful/internal/wfcore"
	_ "github.com/crayonlu/wonderful/internal/wftool"
)

// BF-0501-FRONTEND: an in-process frontend (wf acp) attaches an approval
// channel with SetFrontendHook. Without a tty the approval.policy plugin still
// opens tickets and routes each ApprovalRequested to the hook, which answers
// through Ask.OnAnswer.

type hookAsk struct {
	ticket uint64
	kind   string
	target string
	answer func(wfcore.Answer)
}

func approvalGraph(t *testing.T) (wfcore.ToolRegistry, func()) {
	t.Helper()
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"tool.registry", wfapproval.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	reg, ok := wfcore.Get[wfcore.ToolRegistry](run.Ctx("tool.registry"))
	if !ok {
		run.Shutdown()
		t.Fatal("tool registry missing")
	}
	return reg, run.Shutdown
}

func writeApprovalTOML(t *testing.T, body string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "wf.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", p)
}

func startWrite(t *testing.T, reg wfcore.ToolRegistry, called *atomic.Int32) chan []wfcore.ToolResult {
	t.Helper()
	if err := reg.(wfcore.ToolRegistrar).Register("write", fakeTool{called: called}); err != nil {
		t.Fatal(err)
	}
	done := make(chan []wfcore.ToolResult, 1)
	go func() {
		res, _ := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
			{ID: "c1", Name: "write", Args: json.RawMessage(`{"path":"/tmp/x","content":"y"}`)},
		})
		done <- res
	}()
	return done
}

func waitHookAsk(t *testing.T, asks chan hookAsk) hookAsk {
	t.Helper()
	select {
	case a := <-asks:
		return a
	case <-time.After(2 * time.Second):
		t.Fatal("frontend approval hook was not called")
		return hookAsk{}
	}
}

func TestFrontendHookAllowsWithoutTTY(t *testing.T) {
	writeApprovalTOML(t, "[approval]\nmode = \"ask\"\n")
	t.Setenv("WF_APPROVAL_TTY", "0")
	asks := make(chan hookAsk, 1)
	restore := wfapproval.SetFrontendHook(func(ticket uint64, kind, target string, answer func(wfcore.Answer)) {
		asks <- hookAsk{ticket: ticket, kind: kind, target: target, answer: answer}
	})
	defer restore()

	reg, stop := approvalGraph(t)
	defer stop()
	var called atomic.Int32
	done := startWrite(t, reg, &called)
	a := waitHookAsk(t, asks)
	if a.ticket == 0 || a.kind != string(wfcore.ActionFsWrite) || a.target != "/tmp/x" {
		t.Fatalf("hook args = %+v", a)
	}
	if called.Load() != 0 {
		t.Fatal("tool ran before the frontend answered")
	}
	a.answer(wfcore.AnswerYes)
	res := <-done
	if len(res) != 1 || res[0].IsError {
		t.Fatalf("result = %+v", res)
	}
	if called.Load() != 1 {
		t.Fatal("tool did not run after a yes answer")
	}
}

func TestFrontendHookDenyBlocksTool(t *testing.T) {
	writeApprovalTOML(t, "[approval]\nmode = \"ask\"\n")
	t.Setenv("WF_APPROVAL_TTY", "0")
	asks := make(chan hookAsk, 1)
	restore := wfapproval.SetFrontendHook(func(ticket uint64, kind, target string, answer func(wfcore.Answer)) {
		asks <- hookAsk{ticket: ticket, kind: kind, target: target, answer: answer}
	})
	defer restore()

	reg, stop := approvalGraph(t)
	defer stop()
	var called atomic.Int32
	done := startWrite(t, reg, &called)
	a := waitHookAsk(t, asks)
	a.answer(wfcore.AnswerNo)
	res := <-done
	if len(res) != 1 || !res[0].IsError || !strings.Contains(res[0].Content, "WF6001") {
		t.Fatalf("result = %+v", res)
	}
	if called.Load() != 0 {
		t.Fatal("tool ran despite a no answer")
	}
}

// Without a hook and without a tty the plugin keeps the fail-closed WF6002
// behavior, so installing the hook is what enables tickets.
func TestNoFrontendHookKeepsHeadlessDeny(t *testing.T) {
	writeApprovalTOML(t, "[approval]\nmode = \"ask\"\n")
	t.Setenv("WF_APPROVAL_TTY", "0")
	reg, stop := approvalGraph(t)
	defer stop()
	var called atomic.Int32
	done := startWrite(t, reg, &called)
	res := <-done
	if len(res) != 1 || !res[0].IsError || !strings.Contains(res[0].Content, "WF6002") {
		t.Fatalf("result = %+v", res)
	}
	if called.Load() != 0 {
		t.Fatal("tool ran without an approval channel")
	}
}
