package wfrun

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfapproval"
	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcontinue"
	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfhooks"
	"github.com/crayonlu/wonderful/internal/wfplan"
	"github.com/crayonlu/wonderful/internal/wfpolicy"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wfredact"
	"github.com/crayonlu/wonderful/internal/wfsessearch"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// RuntimeState is the coarse activity state of one persistent session runtime.
type RuntimeState string

const (
	RuntimeIdle       RuntimeState = "idle"
	RuntimeRunning    RuntimeState = "running"
	RuntimeNeedsInput RuntimeState = "needs_input"
	RuntimeClosed     RuntimeState = "closed"
)

// TurnDriver is the explicit seam between a host (C/S server) and a persistent
// multi-turn session runtime (issue 0807). Hosts never touch plugin internals.
type TurnDriver interface {
	SessionID() string
	ChainID() string
	State() RuntimeState
	SubmitPrompt(ctx context.Context, prompt string, sink wfcore.EventSink) (wfcli.HeadlessResponse, error)
	Steer(ctx context.Context, text string) error
	FollowUp(ctx context.Context, text string) error
	Interrupt(ctx context.Context) error
	Compact(ctx context.Context, instructions string) error
	Close() error
	// BindControlSeams attaches this runtime to a wfcontrol.ControlCtx so
	// turn.steer, turn.follow_up, turn.interrupt and context.compact run for real.
	BindControlSeams(cx *wfcontrol.ControlCtx)
}

// ContextUsageReader is an optional read-only seam implemented by *runtime so
// a host (C/S server) can read context occupancy without touching plugin
// internals (issue 0835).
type ContextUsageReader interface {
	ContextUsage() (usedTokens, windowTokens int)
}

// SessionSeams carries optional remote interaction callbacks installed via
// Scope at graph construction time (0808 / 0809).
type SessionSeams struct {
	Approver func(ctx context.Context, sessionID string, ticket uint64, kind, target, toolCallID string) (wfcore.Answer, error)
	Ask      func(ctx context.Context, qs []AskQuestionView) (AskOutcomeView, error)
	// OnSubagent observes subagent lifecycle start/stop events without
	// displacing hook observers.
	OnSubagent func(ev SubagentEventView)
	// OnStateChange observes runtime activity transitions (idle/running/
	// needs_input/closed) so the host can keep its roster in sync.
	OnStateChange func(state RuntimeState)
	// PlanReview asks the host to review a submitted plan (issue 0826).
	// Returning approve / request_changes / quit drives the plan gate.
	PlanReview func(ctx context.Context, v PlanReviewView) (PlanReviewDecision, error)
}

// PlanReviewView is the protocol-neutral plan review request sent to a host.
type PlanReviewView struct {
	SessionID string `json:"sessionId"`
	PlanFile  string `json:"planFile"`
	PlanText  string `json:"planText"`
	Source    string `json:"source"` // inline | file
}

// PlanReviewDecision is the host's answer to a plan review.
type PlanReviewDecision struct {
	Decision string `json:"decision"` // approve | request_changes | quit
	Comment  string `json:"comment,omitempty"`
}

// SubagentEventView is the protocol-neutral subagent lifecycle event.
type SubagentEventView struct {
	Type       string `json:"type"` // start | stop
	ID         string `json:"id"`
	Parent     string `json:"parent,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Name       string `json:"name,omitempty"`
	StopReason string `json:"stopReason,omitempty"`
}

type runtime struct {
	mu          sync.Mutex // serializes turns (FIFO prompt queue)
	stateMu     sync.RWMutex
	state       RuntimeState
	req         wfcli.HeadlessRequest
	sessionID   string
	chain       wfcore.ChainID
	cfgPath     string
	model       string
	running     *wfcore.Running
	sess        *wfdurable.Session
	engine      wfcore.TurnEngine
	hooks       *wfhooks.Engine
	comp        wfcore.Compactor
	pol         *wfpolicy.Policy
	polCleanup  func()
	planEntered bool
	planMode    bool // entered through the plan.enter control seam (0826)
	cancelTurn  context.CancelFunc
	onInterrupt []func()
	onState     func(RuntimeState)
	closeOnce   sync.Once
	closeErr    error
	// lastUsedTokens is the latest turn's authoritative context occupancy,
	// guarded by stateMu (0835).
	lastUsedTokens int
}

// OpenRuntime constructs a persistent runtime from a headless request.
func OpenRuntime(ctx context.Context, req wfcli.HeadlessRequest) (TurnDriver, error) {
	return openRuntime(ctx, req, SessionSeams{})
}

// OpenSessionRuntime constructs a persistent runtime with explicit remote
// interaction seams (approver and ask handler) for a C/S server.
func OpenSessionRuntime(ctx context.Context, req wfcli.HeadlessRequest, seams SessionSeams) (TurnDriver, error) {
	return openRuntime(ctx, req, seams)
}

func openRuntime(ctx context.Context, req wfcli.HeadlessRequest, seams SessionSeams) (*runtime, error) {
	sessionID := req.SessionID
	if sessionID == "" {
		sessionID = wfcore.ScopeString(ctx, wfcore.ScopeSessionID, "WF_SESSION_ID")
	}
	if sessionID == "" {
		sessionID = NewSessionID()
	}
	ws := wfcore.ScopeString(ctx, wfcore.ScopeWorkspace, "WF_WORKSPACE")
	pol, cfgPath, cleanupPol, err := preparePolicy(ctx, req.TrustProject, ws)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*runtime, error) { cleanupPol(); return nil, e }
	if err := checkManagedModel(pol, req.Model); err != nil {
		return fail(err)
	}
	baseCtx := ctx
	if ws != "" {
		baseCtx = wfcore.WithScopeValue(baseCtx, wfcore.ScopeWorkspace, ws)
	}
	baseCtx = wfcore.WithScopeValue(baseCtx, wfcore.ScopeConfigPath, cfgPath)
	baseCtx = wfcore.WithScopeValue(baseCtx, wfcore.ScopeSessionID, sessionID)

	model, err := resolveModelFor(baseCtx, req.Model)
	if err != nil {
		return fail(err)
	}

	if seams.Approver != nil {
		appr := func(c context.Context, r wfapproval.ApprovalRequest) (wfcore.Answer, error) {
			return seams.Approver(c, sessionID, r.Ticket, r.Kind, r.Target, r.ToolCallID)
		}
		baseCtx = wfcore.WithScopeValue(baseCtx, wfapproval.ScopeApprovalApprover, wfapproval.SessionApprover(appr))
	}
	if seams.Ask != nil {
		cb := seams.Ask
		h := wfask.Handler(askHandlerFunc(func(ctx context.Context, qs []wfask.Question) (wfask.AskOutcome, error) {
			views := make([]AskQuestionView, 0, len(qs))
			for _, q := range qs {
				v := AskQuestionView{ID: q.ID, Header: q.Header, Question: q.Question, MultiSelect: q.MultiSelect, AllowCustom: q.AllowCustom}
				for _, o := range q.Options {
					v.Options = append(v.Options, AskOptionView{Label: o.Label, Description: o.Description})
				}
				views = append(views, v)
			}
			out, err := cb(ctx, views)
			if err != nil {
				return nil, err
			}
			switch out.Outcome {
			case "answered":
				items := make([]wfask.AnswerItem, 0, len(out.Answers))
				for _, a := range out.Answers {
					items = append(items, wfask.AnswerItem{ID: a.ID, Selected: a.Selected, Custom: a.Custom})
				}
				return wfask.Answered{Answers: items}, nil
			case "cancelled":
				return wfask.Cancelled{Reason: out.Reason}, nil
			case "timed_out":
				return wfask.TimedOut{TimeoutMs: out.TimeoutMs}, nil
			case "no_response", "":
				return wfask.NoResponse{Policy: wfask.HeadlessPolicy(out.Policy)}, nil
			default:
				return wfask.Cancelled{Reason: "unknown outcome"}, nil
			}
		}))
		baseCtx = wfcore.WithScopeValue(baseCtx, wfask.ScopeAskHandler, h)
	}

	ep := enabledPluginsFor(baseCtx)
	if seams.Approver != nil {
		hasAppr := false
		for _, id := range ep.Enable {
			if id == wfapproval.PluginID {
				hasAppr = true
			}
		}
		if !hasAppr {
			ep.Enable = append(ep.Enable, wfapproval.PluginID)
		}
	}
	g, err := wfcore.NewResolvedGraph(ep)
	if err != nil {
		return fail(err)
	}
	running, err := g.InstantiateContext(baseCtx)
	if err != nil {
		return fail(err)
	}
	rt := &runtime{
		state: RuntimeIdle, req: req, sessionID: sessionID,
		chain: wfcore.ChainID("session-" + sessionID), cfgPath: cfgPath,
		model: model, running: running, pol: pol, polCleanup: cleanupPol,
		onState: seams.OnStateChange,
	}
	if running.Ctx(wfprovider.PluginID) == nil {
		running.Shutdown()
		return fail(&wfcore.WFError{Code: wfcore.WF1005, Op: "plugin_unavailable",
			Msg: string(wfprovider.PluginID) + " is not in the resolved graph"})
	}
	rt.engine, err = service[wfcore.TurnEngine](running, "engine.default")
	if err != nil {
		running.Shutdown()
		return fail(err)
	}
	rt.sess, err = service[*wfdurable.Session](running, "session.sqlite")
	if err != nil {
		running.Shutdown()
		return fail(err)
	}
	if red, ok := wfcore.Get[*wfredact.Redactor](running.Ctx(wfredact.PluginID)); ok && red != nil && !red.Disabled() {
		rt.sess.SetRedactor(red.Redact)
	}
	wireToolActivation(baseCtx, running, rt.sess)
	if err := recordPolicy(baseCtx, rt.sess, pol); err != nil {
		running.Shutdown()
		return fail(err)
	}
	installPolicyGuard(running, pol)
	bindSubagentRunner(running, sessionID)
	rt.hooks = newHooksEngine(running, sessionID, workspaceFor(baseCtx))
	if rt.hooks != nil {
		rt.hooks.SessionStart(baseCtx)
		wireHookEvents(baseCtx, running, rt.hooks)
	}
	rt.comp = compactor(running)
	wireRuntimeState(running, rt.comp)
	if seams.OnSubagent != nil {
		if cx := running.Ctx(wfsubagent.PluginID); cx != nil {
			if rtSub, ok := wfcore.Get[*wfsubagent.Runtime](cx); ok && rtSub != nil {
				cb := seams.OnSubagent
				rtSub.AddSink(func(ev wfsubagent.Event) {
					cb(SubagentEventView{
						Type: ev.Type, ID: ev.ID, Parent: ev.Parent, Kind: string(ev.Kind),
						Name: ev.Name, StopReason: string(ev.StopReason),
					})
				})
			}
		}
	}
	if seams.PlanReview != nil {
		if g, err := planGate(running); err == nil && g != nil {
			cb := seams.PlanReview
			g.SetReviewer(func(ctx context.Context, planFile, planText string) (wfplan.ReviewDecision, error) {
				d, err := cb(ctx, PlanReviewView{SessionID: sessionID, PlanFile: planFile, PlanText: planText, Source: "file"})
				if err != nil {
					return wfplan.ReviewDecision{}, err
				}
				return wfplan.ReviewDecision{Decision: d.Decision, Comment: d.Comment}, nil
			})
		}
	}
	return rt, nil
}

// workspace resolves the runtime workspace from Scope (never process-global).
func workspaceFor(ctx context.Context) string {
	if ws := wfcore.ScopeString(ctx, wfcore.ScopeWorkspace, "WF_WORKSPACE"); ws != "" {
		return ws
	}
	ws, _ := os.Getwd()
	return ws
}

func (r *runtime) SessionID() string { return r.sessionID }
func (r *runtime) ChainID() string   { return string(r.chain) }
func (r *runtime) PlanGate() *wfplan.Gate {
	g, _ := planGate(r.running)
	return g
}

func (r *runtime) State() RuntimeState {
	r.stateMu.RLock()
	defer r.stateMu.RUnlock()
	return r.state
}

func (r *runtime) setState(s RuntimeState) {
	r.stateMu.Lock()
	if r.state == RuntimeClosed {
		r.stateMu.Unlock()
		return
	}
	prev := r.state
	r.state = s
	r.stateMu.Unlock()
	if prev != s && r.onState != nil {
		r.onState(s)
	}
}

func (r *runtime) RunWithRequest(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
	return r.runLocked(ctx, req)
}

func (r *runtime) SubmitPrompt(ctx context.Context, prompt string, sink wfcore.EventSink) (wfcli.HeadlessResponse, error) {
	req := r.req
	req.Prompt = prompt
	req.Resend = false
	if sink != nil {
		req.Sink = sink
	}
	return r.runLocked(ctx, req)
}

// SubmitPromptWithAttachments submits a prompt with local attachment file paths
// ingested via attach.image (images / PDFs) and persisted on the user turn.
// Optional interface discovered by the server without widening TurnDriver.
func (r *runtime) SubmitPromptWithAttachments(ctx context.Context, prompt string, attachments []string, sink wfcore.EventSink) (wfcli.HeadlessResponse, error) {
	req := r.req
	req.Prompt = prompt
	req.Attachments = append([]string(nil), attachments...)
	req.Resend = false
	if sink != nil {
		req.Sink = sink
	}
	return r.runLocked(ctx, req)
}

func (r *runtime) runLocked(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.State() == RuntimeClosed {
		return wfcli.HeadlessResponse{}, &wfcore.WFError{Code: wfcore.WF8003, Op: "runtime_closed", Msg: "session runtime is closed"}
	}
	turnCtx, cancel := context.WithCancel(ctx)
	r.stateMu.Lock()
	r.cancelTurn = cancel
	r.stateMu.Unlock()
	defer func() {
		cancel()
		r.stateMu.Lock()
		r.cancelTurn = nil
		r.stateMu.Unlock()
		r.setState(RuntimeIdle)
	}()
	r.setState(RuntimeRunning)
	return r.executeTurn(turnCtx, req)
}

func (r *runtime) executeTurn(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
	running, sess, conv := r.running, r.sess, wfdurable.RootConversationID
	if s, ok := r.engine.(wfcore.EventSinkSetter); ok {
		s.SetAgentSink(req.Sink)
	}
	if cx := running.Ctx(wfask.PluginID); cx != nil {
		if svc, ok := wfcore.Get[*wfask.Service](cx); ok {
			svc.SetAgentSink(req.Sink)
		}
	}

	var gate *wfplan.Gate
	usePlan := req.Plan || r.planMode
	if usePlan {
		g, err := planGate(running)
		if err != nil {
			return wfcli.HeadlessResponse{}, err
		}
		gate = g
		if gate.State() == wfplan.PlanOff {
			if err := gate.Enter(req.Prompt); err != nil {
				return wfcli.HeadlessResponse{}, err
			}
			if err := seedPlanFile(gate.PlanFile(), req.Prompt); err != nil {
				return wfcli.HeadlessResponse{}, err
			}
		}
		gate.SetAutoApprove(req.Approve)
		r.planEntered = true
	}

	asm, err := buildPromptFor(ctx, running, req, r.model, usePlan)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	system := DefaultSystemPrompt
	if asm != nil && len(asm.FrozenPrefix) > 0 {
		system = string(asm.FrozenPrefix)
	}
	if req.Resend {
		return resendLast(ctx, running, sess, conv)
	}
	prefixHash := ""
	if asm != nil {
		prefixHash = asm.Digest
	}
	if err := sess.SetAgent(ctx, conv, wfdurable.AgentState{
		Model: r.model, Cwd: workspaceFor(ctx), MaxTurns: req.MaxTurns, PrefixHash: prefixHash,
	}); err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	userMsg, err := userMessage(ctx, running, req)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	userEntry, err := sess.AppendUserMessage(ctx, conv, userMsg)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	if r.hooks != nil {
		if o := r.hooks.UserPromptSubmit(ctx, req.Prompt); len(o.AdditionalContext) > 0 {
			_, _ = sess.AppendUserMessage(ctx, conv, message.ItemUser{
				ID:              "hook-context",
				SyntheticReason: message.SyntheticSystemReminder,
				Content:         []message.Content{{Type: "text", Text: strings.Join(o.AdditionalContext, "\n")}},
			})
		}
	}
	if err := checkpoint(ctx, running, uint64(userEntry)); err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	if asm != nil {
		if dyn := asm.DynamicText(); dyn != "" {
			today := time.Now().Format("2006-01-02")
			if err := AppendRuntimeContext(ctx, sess, conv, dyn, today); err != nil {
				return wfcli.HeadlessResponse{}, err
			}
		}
	}
	maxTurns := req.MaxTurns
	if maxTurns == 0 {
		maxTurns = r.req.MaxTurns
	}
	retries := req.Retries
	if retries == 0 {
		retries = r.req.Retries
	}
	turnCtx := &wfcore.TurnCtx{
		SessionID: r.sessionID,
		Chain:     r.chain,
		System:    []byte(system),
		Model:     r.model,
		MaxTurns:  maxTurns,
		Retries:   retries,
		Log:       sess.ConversationLog(conv),
		Compactor: r.comp,
		Meter:     meter(running),
		Telemetry: telemetry(running),
		Counter:   counter(running),
		OnRequest: func(rq *wfcore.Request) {
			snap, serr := wfcontinue.SnapshotOf(rq)
			if serr == nil {
				_ = wfcontinue.SaveSnapshot(ctx, sess, conv, snap)
			}
		},
		TodoGate:    buildTodoNudger(running, r.cfgPath),
		ModelHook:   hooksModel(r.hooks),
		CompactHook: hooksCompact(r.hooks),
	}
	out, err := runWithStopHooks(ctx, r.engine, sess, conv, turnCtx, r.hooks)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	r.recordUsage(out.Usage)
	_ = wfcontinue.MarkCommitted(ctx, sess, conv)
	if idx, ok := wfcore.Get[*wfsessearch.Index](running.Ctx(wfsessearch.PluginID)); ok {
		_ = idx.ReindexSession(ctx, r.sessionID)
	}
	resp := wfcli.HeadlessResponse{
		Exit: out.Reason.Kind, Usage: toHeadless(out.Usage),
		AskedUser: askedSince(sess, conv, userEntry),
	}
	if gate != nil {
		approved := gate.State() == wfplan.PlanApproved
		resp.PlanApproved = &approved
	}
	return resp, nil
}

func (r *runtime) Close() error {
	r.closeOnce.Do(func() {
		r.stateMu.Lock()
		r.state = RuntimeClosed
		cancel := r.cancelTurn
		r.stateMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if r.running != nil {
			r.running.Shutdown()
		}
		if r.hooks != nil {
			ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
			r.hooks.SessionEnd(ctx)
			done()
		}
		if r.polCleanup != nil {
			r.polCleanup()
		}
	})
	return r.closeErr
}

// Compile-time interface checks.
var (
	_ TurnDriver         = (*runtime)(nil)
	_ ContextUsageReader = (*runtime)(nil)
	_ wfask.Handler      = askHandlerFunc(nil)
)
