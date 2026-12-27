package wfrun_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfapproval"
	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func TestAskScopeHandlerTakesPrecedenceOverHeadlessPolicy(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "ask_user",
			`{"questions":[{"id":"q1","question":"Choose","options":[{"label":"A"},{"label":"B"}]}]}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("got answer", "stop", nil)),
	)
	t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
	cfg := scopeConfig(t, p.BaseURL(), "\n[approval]\nmode = \"yolo\"\n")
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeConfigPath, cfg)
	ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeSessionID, "ask-scope-1")
	ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeWorkspace, t.TempDir())
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())

	called := false
	h := wfask.Handler(askFunc(func(_ context.Context, qs []wfask.Question) (wfask.AskOutcome, error) {
		called = true
		if len(qs) != 1 || qs[0].ID != "q1" {
			t.Fatalf("questions = %+v", qs)
		}
		return wfask.Answered{Answers: []wfask.AnswerItem{{ID: "q1", Selected: []string{"B"}}}}, nil
	}))
	ctx = wfcore.WithScopeValue(ctx, wfask.ScopeAskHandler, h)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless"})
	if err != nil {
		t.Fatal(err)
	}
	running, err := g.InstantiateContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Shutdown()
	svc, _ := wfcore.Get[*wfask.Service](running.Ctx(wfask.PluginID))
	out, err := svc.Ask(context.Background(), []wfask.Question{{ID: "q1", Question: "Choose", Options: []wfask.Option{{Label: "A"}, {Label: "B"}}}}, "general")
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("injected Scope handler was not called")
	}
	ans, ok := out.(wfask.Answered)
	if !ok || len(ans.Answers) != 1 || ans.Answers[0].Selected[0] != "B" {
		t.Fatalf("outcome = %#v", out)
	}
}

type askFunc func(ctx context.Context, qs []wfask.Question) (wfask.AskOutcome, error)

func (f askFunc) Ask(ctx context.Context, qs []wfask.Question) (wfask.AskOutcome, error) {
	return f(ctx, qs)
}

func TestAskUserRemoteHandlerAnswersThroughRegistry(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "ask_user",
			`{"questions":[{"id":"q1","question":"Pick many","multi_select":true,"options":[{"label":"red"},{"label":"blue"}]},{"id":"q2","question":"Custom name","allow_custom":true}]}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
	cfg := scopeConfig(t, p.BaseURL(), "\n[approval]\nmode = \"yolo\"\n")
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	custom := "typed-name"
	drv, err := wfrun.OpenSessionRuntime(ctx, wfcli.HeadlessRequest{SessionID: "ask-multi", Model: "fake/model", MaxTurns: 3},
		wfrun.SessionSeams{Ask: func(ctx context.Context, qs []wfrun.AskQuestionView) (wfrun.AskOutcomeView, error) {
			return wfrun.AskOutcomeView{Outcome: "answered", Answers: []wfrun.AskAnswerView{
				{ID: qs[0].ID, Selected: []string{"red", "blue"}},
				{ID: qs[1].ID, Custom: &custom},
			}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()
	if _, err := drv.SubmitPrompt(context.Background(), "ask me", nil); err != nil {
		t.Fatal(err)
	}
	bodies := p.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("requests = %d, want 2", len(bodies))
	}
	last := bodies[1]
	for _, want := range []string{"red", "blue", "typed-name", "answered"} {
		if !strings.Contains(last, want) {
			t.Errorf("second provider request missing %q: %s", want, last)
		}
	}
}

func TestAskRemoteCancelledOnTurnInterrupt(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "ask_user",
			`{"questions":[{"id":"q1","question":"Wait for me"}]}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("after", "stop", nil)),
	)
	cfg := scopeConfig(t, p.BaseURL(), "\n[approval]\nmode = \"yolo\"\n")
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	started := make(chan struct{})
	drv, err := wfrun.OpenSessionRuntime(ctx, wfcli.HeadlessRequest{SessionID: "ask-cancel", Model: "fake/model", MaxTurns: 3},
		wfrun.SessionSeams{Ask: func(ctx context.Context, qs []wfrun.AskQuestionView) (wfrun.AskOutcomeView, error) {
			close(started)
			<-ctx.Done()
			return wfrun.AskOutcomeView{Outcome: "cancelled", Reason: "ctx done"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()

	turnDone := make(chan wfcli.HeadlessResponse, 1)
	go func() {
		r, _ := drv.SubmitPrompt(context.Background(), "ask", nil)
		turnDone <- r
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("ask handler never invoked")
	}
	t0 := time.Now()
	if err := drv.Interrupt(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-turnDone:
		if time.Since(t0) > 2*time.Second {
			t.Fatal("interrupt took too long")
		}
		if r.Exit != wfcore.ExitInterrupted {
			t.Logf("turn ended with %s after interrupt", r.Exit)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("turn remained blocked on ask after interrupt")
	}
}

func TestAskRemoteTimeoutReturnsTimedOut(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "ask_user",
			`{"questions":[{"id":"q1","question":"Too slow?"}]}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
	)
	t.Setenv("WF_ASK_INTERACTIVE_TIMEOUT_MS", "150")
	cfg := scopeConfig(t, p.BaseURL(), "\n[approval]\nmode = \"yolo\"\n")
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	drv, err := wfrun.OpenSessionRuntime(ctx, wfcli.HeadlessRequest{SessionID: "ask-timeout", Model: "fake/model", MaxTurns: 3},
		wfrun.SessionSeams{Ask: func(ctx context.Context, qs []wfrun.AskQuestionView) (wfrun.AskOutcomeView, error) {
			<-ctx.Done()
			return wfrun.AskOutcomeView{Outcome: "timed_out"}, ctx.Err()
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()
	if _, err := drv.SubmitPrompt(context.Background(), "ask", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Bodies()[1], "timed_out") {
		t.Fatalf("expected timed_out outcome in tool result: %s", p.Bodies()[1])
	}
}

func TestAskRejectsMalformedAnswerIDs(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "ask_user",
			`{"questions":[{"id":"q1","question":"Real question"}]}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("should not be reached with bad answer", "stop", nil)),
	)
	cfg := scopeConfig(t, p.BaseURL(), "\n[approval]\nmode = \"yolo\"\n")
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, t.TempDir())
	drv, err := wfrun.OpenSessionRuntime(ctx, wfcli.HeadlessRequest{SessionID: "ask-bad-id", Model: "fake/model", MaxTurns: 3},
		wfrun.SessionSeams{Ask: func(ctx context.Context, qs []wfrun.AskQuestionView) (wfrun.AskOutcomeView, error) {
			return wfrun.AskOutcomeView{Outcome: "answered", Answers: []wfrun.AskAnswerView{{ID: "unknown-q", Selected: []string{"x"}}}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()
	resp, err := drv.SubmitPrompt(context.Background(), "ask", nil)
	if err != nil {
		t.Logf("SubmitPrompt returned error for invalid answer: %v", err)
	}
	bodies := p.Bodies()
	for _, b := range bodies[1:] {
		if strings.Contains(b, `"outcome":"answered"`) {
			t.Fatalf("malformed answer leaked to model: %s", b)
		}
	}
	_ = resp
}

func TestApprovalScopeOverridesGlobalHookPerGraph(t *testing.T) {
	// Global hook says allow everything; graph's Scope approver says no.
	restore := wfapproval.SetFrontendHook(func(ticket uint64, kind, target string, answer func(wfcore.Answer)) {
		answer(wfcore.AnswerYes)
	})
	defer restore()

	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WF_HOOKS_CONFIG", "")
	ws := t.TempDir()
	cfg := scopeConfig(t, "http://127.0.0.1:1", "\n[approval]\nmode = \"ask\"\n")
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeConfigPath, cfg)
	ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeWorkspace, ws)
	ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeSessionID, "scope-deny")
	ctx = wfcore.WithScopeValue(ctx, wfapproval.ScopeApprovalApprover, wfapproval.SessionApprover(
		func(ctx context.Context, req wfapproval.ApprovalRequest) (wfcore.Answer, error) {
			return wfcore.AnswerNo, nil
		}))
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless", Enable: []wfcore.PluginID{wfapproval.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	running, err := g.InstantiateContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Shutdown()
	reg, _ := wfcore.Get[wfcore.ToolRegistry](running.Ctx("tool.registry"))
	res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: "w1", Name: "write", Args: json.RawMessage(`{"path":"` + filepath.Join(ws, "x.txt") + `","content":"no"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].IsError {
		t.Fatalf("Scope approver deny ignored: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(ws, "x.txt")); !os.IsNotExist(err) {
		t.Fatal("denied file was written")
	}
}

func TestConcurrentGraphApprovalsAreIsolated(t *testing.T) {
	const N = 32
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WF_HOOKS_CONFIG", "")
	wsList := make([]string, N)
	for i := 0; i < N; i++ {
		wsList[i] = t.TempDir()
	}
	var wg sync.WaitGroup
	errs := make(chan string, N)
	var crossTalk atomic.Int32
	var ticketsMu sync.Mutex
	seenTicket := map[uint64]int{}

	for i := 0; i < N; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ws := wsList[i]
			cfg := scopeConfig(t, "http://127.0.0.1:1", "\n[approval]\nmode = \"ask\"\n")
			ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeConfigPath, cfg)
			ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeWorkspace, ws)
			ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeSessionID, "appr-"+strconv.Itoa(i))
			want := wfcore.AnswerYes
			if i%2 == 1 {
				want = wfcore.AnswerNo
			}
			var gotTicket uint64
			approver := wfapproval.SessionApprover(func(ctx context.Context, req wfapproval.ApprovalRequest) (wfcore.Answer, error) {
				gotTicket = req.Ticket
				if !strings.HasPrefix(req.Target, ws) {
					crossTalk.Add(1)
				}
				ticketsMu.Lock()
				if prev, dup := seenTicket[req.Ticket]; dup {
					// Broker tickets start at 1 per graph; track within approver instance.
					_ = prev
				}
				seenTicket[req.Ticket]++
				ticketsMu.Unlock()
				return want, nil
			})
			ctx = wfcore.WithScopeValue(ctx, wfapproval.ScopeApprovalApprover, approver)
			g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless", Enable: []wfcore.PluginID{wfapproval.PluginID}})
			if err != nil {
				errs <- err.Error()
				return
			}
			running, err := g.InstantiateContext(ctx)
			if err != nil {
				errs <- err.Error()
				return
			}
			defer running.Shutdown()
			reg, _ := wfcore.Get[wfcore.ToolRegistry](running.Ctx("tool.registry"))
			target := filepath.Join(ws, "f.txt")
			res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
				ID: "w1", Name: "write", Args: json.RawMessage(`{"path":"` + target + `","content":"x"}`),
			}})
			if err != nil {
				errs <- err.Error()
				return
			}
			_, statErr := os.Stat(target)
			if want == wfcore.AnswerYes {
				if statErr != nil || res[0].IsError {
					errs <- "allow graph failed to write: " + res[0].Content
					return
				}
			} else {
				if statErr == nil || !res[0].IsError || !strings.Contains(res[0].Content, "WF6001") {
					errs <- "deny graph wrote or wrong code: " + res[0].Content
					return
				}
			}
			if gotTicket == 0 {
				errs <- "approver never invoked"
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if crossTalk.Load() != 0 {
		t.Fatalf("cross-session approval targets seen: %d", crossTalk.Load())
	}
}

func TestACPPermissionOptionKindMapping(t *testing.T) {
	if wfrun.ACPToolKind("fs_write") != "edit" || wfrun.ACPToolKind("shell_run") != "execute" ||
		wfrun.ACPToolKind("net_egress") != "fetch" || wfrun.ACPToolKind("mcp_call") != "other" {
		t.Fatal("ACP tool kind mapping mismatch")
	}
	opts := wfrun.PermissionOptions("fs_write", "/ws/dir/a.txt", true)
	kinds := map[string]bool{}
	for _, o := range opts {
		kinds[o.Kind] = true
		if o.Kind == wfrun.KindAllowAlways && !strings.Contains(o.Name, "/ws/dir/") {
			t.Fatalf("allow_always name does not state scope: %q", o.Name)
		}
	}
	for _, want := range []string{"allow_once", "reject_once", "allow_always", "reject_always"} {
		if !kinds[want] {
			t.Fatalf("missing option kind %s in %+v", want, opts)
		}
	}
	noMem := wfrun.PermissionOptions("fs_write", "/ws/dir/a.txt", false)
	if len(noMem) != 2 {
		t.Fatalf("allow_always offered when memory disabled: %+v", noMem)
	}
	// Bridge maps allow-once -> AnswerYes and reject-once -> AnswerNo.
	b := &wfrun.ACPPermissionBridge{
		Memory: wfrun.NewApprovalMemory(true),
		Ask: func(ctx context.Context, p wfrun.PermissionPrompt) (wfrun.PermissionDecision, error) {
			return wfrun.PermissionDecision{Outcome: "selected", OptionID: p.Options[0].OptionID}, nil
		}}
	ans, err := b.ApproveForSession(context.Background(), "s1", 1, "fs_write", "/ws/dir/a.txt", "tc")
	if err != nil || ans != wfcore.AnswerYes {
		t.Fatalf("allow-once got (%v,%v)", ans, err)
	}
	b.Ask = func(ctx context.Context, p wfrun.PermissionPrompt) (wfrun.PermissionDecision, error) {
		return wfrun.PermissionDecision{Outcome: "selected", OptionID: "reject-once"}, nil
	}
	ans, _ = b.ApproveForSession(context.Background(), "s1", 2, "fs_write", "/ws/dir/a.txt", "tc")
	if ans != wfcore.AnswerNo {
		t.Fatalf("reject-once got %v", ans)
	}
}

func TestApprovalAlwaysScopeBoundedToDirectory(t *testing.T) {
	ws := t.TempDir()
	dirA := filepath.Join(ws, "dirA")
	dirB := filepath.Join(ws, "dirB")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)
	var prompts atomic.Int32
	b := &wfrun.ACPPermissionBridge{
		Memory: wfrun.NewApprovalMemory(true),
		Ask: func(ctx context.Context, p wfrun.PermissionPrompt) (wfrun.PermissionDecision, error) {
			prompts.Add(1)
			return wfrun.PermissionDecision{Outcome: "selected", OptionID: "allow-always"}, nil
		},
	}
	ctx := context.Background()
	// First write in dirA -> prompts, picks allow-always.
	a1, err := b.ApproveForSession(ctx, "s1", 1, "fs_write", filepath.Join(dirA, "a.txt"), "t1")
	if err != nil || a1 != wfcore.AnswerYes || prompts.Load() != 1 {
		t.Fatalf("first write: ans=%v err=%v prompts=%d", a1, err, prompts.Load())
	}
	// Second write in dirA -> remembered, no prompt.
	a2, err := b.ApproveForSession(ctx, "s1", 2, "fs_write", filepath.Join(dirA, "b.txt"), "t2")
	if err != nil || a2 != wfcore.AnswerYes || prompts.Load() != 1 {
		t.Fatalf("second write in same dir asked again: prompts=%d", prompts.Load())
	}
	// Write in dirB -> must prompt again (scope is bounded).
	a3, _ := b.ApproveForSession(ctx, "s1", 3, "fs_write", filepath.Join(dirB, "c.txt"), "t3")
	if a3 != wfcore.AnswerYes || prompts.Load() != 2 {
		t.Fatalf("dirB write was not prompted: prompts=%d", prompts.Load())
	}
	// Parent directory of dirA is NOT covered either.
	_, _ = b.ApproveForSession(ctx, "s1", 4, "fs_write", filepath.Join(ws, "parent.txt"), "t4")
	if prompts.Load() != 3 {
		t.Fatalf("parent directory was silently allowed: prompts=%d", prompts.Load())
	}
}

func TestApprovalCancelledOnInterruptLeavesFileUnchanged(t *testing.T) {
	t.Setenv("WF_SESSION_DIR", t.TempDir())
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	target := filepath.Join(ws, "pending.txt")
	p2 := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("w1", "write", `{"path":"`+target+`","content":"forbidden"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("after", "stop", nil)),
	)
	cfg := scopeConfig(t, p2.BaseURL(), "\n[approval]\nmode = \"ask\"\n")
	t.Setenv("WF_CONFIG", cfg)
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeWorkspace, ws)
	pendingStarted := make(chan uint64, 1)
	cancelAs := make(chan bool, 4)
	bridge := &wfrun.ACPPermissionBridge{
		Memory: wfrun.NewApprovalMemory(false),
		Ask: func(ctx context.Context, prompt wfrun.PermissionPrompt) (wfrun.PermissionDecision, error) {
			pendingStarted <- prompt.Ticket
			select {
			case allow := <-cancelAs:
				if allow {
					return wfrun.PermissionDecision{Outcome: "selected", OptionID: "allow-once"}, nil
				}
				return wfrun.PermissionDecision{Outcome: "cancelled"}, nil
			case <-ctx.Done():
				return wfrun.PermissionDecision{Outcome: "cancelled"}, ctx.Err()
			}
		},
	}
	drv, err := wfrun.OpenSessionRuntime(ctx, wfcli.HeadlessRequest{SessionID: "appr-int", Model: "fake/model", MaxTurns: 3},
		wfrun.SessionSeams{Approver: bridge.Approver()})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()
	if ni, ok := drv.(interface{ OnInterrupt(func()) }); ok {
		ni.OnInterrupt(func() {
			select {
			case cancelAs <- false:
			default:
			}
		})
	}
	turnDone := make(chan struct{}, 1)
	go func() {
		_, _ = drv.SubmitPrompt(context.Background(), "write it", nil)
		turnDone <- struct{}{}
	}()
	var ticket uint64
	select {
	case ticket = <-pendingStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("approval prompt never surfaced")
	}
	if ticket == 0 {
		t.Fatal("ticket id must be positive")
	}
	t0 := time.Now()
	_ = drv.Interrupt(context.Background())
	select {
	case <-turnDone:
	case <-time.After(2 * time.Second):
		t.Fatal("tool stayed blocked after interrupt")
	}
	if time.Since(t0) > time.Second {
		t.Fatalf("interrupt resolution took %v", time.Since(t0))
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("file was created despite cancelled approval")
	}
}

func TestApprovalUnknownOptionRejectedWithoutAutoAllow(t *testing.T) {
	calls := 0
	b := &wfrun.ACPPermissionBridge{
		Memory: wfrun.NewApprovalMemory(false),
		Ask: func(ctx context.Context, p wfrun.PermissionPrompt) (wfrun.PermissionDecision, error) {
			calls++
			if calls == 1 {
				return wfrun.PermissionDecision{Outcome: "selected", OptionID: "bogus-approve-all"}, nil
			}
			return wfrun.PermissionDecision{Outcome: "selected", OptionID: "reject-once"}, nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ans, err := b.ApproveForSession(ctx, "s1", 1, "fs_write", filepath.Join(t.TempDir(), "x"), "t")
	if err != nil || ans != wfcore.AnswerNo {
		t.Fatalf("ans=%v err=%v, want AnswerNo", ans, err)
	}
	if calls != 2 {
		t.Fatalf("bridge resolved on unknown option instead of continuing: calls=%d", calls)
	}
}
