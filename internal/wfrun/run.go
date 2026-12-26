// Package wfrun wires `wf run` to the real plugin graph: it boots the
// headless preset, appends the prompt to the durable conversation, drives one
// engine turn, and reports the typed outcome.
package wfrun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfapproval"
	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcontext"
	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	"github.com/crayonlu/wonderful/internal/wfcontinue"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfplan"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wfredact"
	"github.com/crayonlu/wonderful/internal/wfsessearch"
	"github.com/crayonlu/wonderful/internal/wfshell"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
	"github.com/crayonlu/wonderful/internal/wftelemetry"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// Preset is the plugin set `wf run` boots.
const Preset = "headless"

// DefaultSystemPrompt is the minimal system prompt until 0205 owns assembly.
const DefaultSystemPrompt = "You are wonderful, a headless coding agent. Use the provided tools when they help. Answer concisely."

// Run implements the headless runner seam.
func Run(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
	if req.Prompt == "" && !req.Resend {
		return wfcli.HeadlessResponse{}, &wfcore.WFError{
			Code: wfcore.WF8003, Op: "missing_prompt", Msg: "--prompt is required",
			Hint: "pass --prompt \"...\"",
		}
	}
	pol, cleanupPolicy, err := applyPolicy(req.TrustProject)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	defer cleanupPolicy()
	if err := checkManagedModel(pol, req.Model); err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	model, err := resolveModel(req.Model)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	// session.sqlite reads its root id from the environment (0002 will replace
	// this); honouring --session-id here makes repeated runs resume the same
	// conversation.
	if req.SessionID != "" {
		// Override any value left by an earlier run in this process: each run
		// builds a fresh graph, so the session root must follow the request.
		os.Setenv("WF_SESSION_ID", req.SessionID)
	}

	if req.ApprovalSink != nil {
		// A frontend (wf acp) supplied an approval channel: with the hook
		// installed the approval.policy plugin opens tickets without a tty
		// and each ApprovalRequested is routed to the frontend (BF-0501-FRONTEND).
		restoreApproval := wfapproval.SetFrontendHook(func(ticket uint64, kind, target string, answer func(wfcore.Answer)) {
			req.ApprovalSink(ticket, kind, target, func(allow bool) {
				a := wfcore.AnswerNo
				if allow {
					a = wfcore.AnswerYes
				}
				answer(a)
			})
		})
		defer restoreApproval()
	}
	g, err := wfcore.NewResolvedGraph(enabledPlugins())
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	running, err := g.Instantiate()
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	defer running.Shutdown()
	installPolicyGuard(running, pol)
	bindSubagentRunner(running, req.SessionID)
	hooksEngine := newHooksEngine(running, req.SessionID)
	if hooksEngine != nil {
		hooksEngine.SessionStart(ctx)
		defer hooksEngine.SessionEnd(ctx)
		wireHookEvents(ctx, running, hooksEngine)
	}

	if running.Ctx(wfprovider.PluginID) == nil {
		return wfcli.HeadlessResponse{}, &wfcore.WFError{Code: wfcore.WF1005, Op: "plugin_unavailable",
			Msg: string(wfprovider.PluginID) + " is not in the resolved graph"}
	}
	engine, err := service[wfcore.TurnEngine](running, "engine.default")
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	sess, err := service[*wfdurable.Session](running, "session.sqlite")
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	// Anything the model echoes (assistant text, tool arguments, tool results)
	// is redacted before it reaches the durable log, so a pasted secret does not
	// sit in the session database in plaintext.
	if red, ok := wfcore.Get[*wfredact.Redactor](running.Ctx(wfredact.PluginID)); ok && red != nil && !red.Disabled() {
		sess.SetRedactor(red.Redact)
	}
	wireToolActivation(ctx, running, sess)
	if err := recordPolicy(ctx, sess, pol); err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	if s, ok := engine.(wfcore.EventSinkSetter); ok {
		s.SetAgentSink(req.Sink)
	}
	// ask_user publishes its question pair to the same stream; without this the
	// headless consumer cannot see that a question was asked and unanswered.
	if cx := running.Ctx(wfask.PluginID); cx != nil {
		if svc, ok := wfcore.Get[*wfask.Service](cx); ok {
			svc.SetAgentSink(req.Sink)
		}
	}

	var gate *wfplan.Gate
	if req.Plan {
		gate, err = planGate(running)
		if err != nil {
			return wfcli.HeadlessResponse{}, err
		}
		if err := gate.Enter(req.Prompt); err != nil {
			return wfcli.HeadlessResponse{}, err
		}
		if err := seedPlanFile(gate.PlanFile(), req.Prompt); err != nil {
			return wfcli.HeadlessResponse{}, err
		}
		gate.SetAutoApprove(req.Approve)
	}

	asm, err := buildPrompt(ctx, running, req, model, req.Plan)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	system := DefaultSystemPrompt
	if asm != nil && len(asm.FrozenPrefix) > 0 {
		system = string(asm.FrozenPrefix)
	}

	conv := wfdurable.RootConversationID
	if req.Resend {
		return resendLast(ctx, running, sess, conv)
	}
	// Persist the model and workspace so a restarted session and session search
	// can see what this run actually used.
	prefixHash := ""
	if asm != nil {
		prefixHash = asm.Digest
	}
	if err := sess.SetAgent(ctx, conv, wfdurable.AgentState{
		Model: model, Cwd: workspace(), MaxTurns: req.MaxTurns, PrefixHash: prefixHash,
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
	if hooksEngine != nil {
		// UserPromptSubmit may advise; only PreToolUse can block (0601).
		if o := hooksEngine.UserPromptSubmit(ctx, req.Prompt); len(o.AdditionalContext) > 0 {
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
	// Dynamic context rides as a tagged user message; Context() pins the newest
	// one right after system so the prefix stays frozen and the latest user
	// input remains the tail of the conversation.
	if asm != nil {
		if dyn := asm.DynamicText(); dyn != "" {
			// Tag the injected context so continue does not mistake it for the
			// user's request.
			today := time.Now().Format("2006-01-02")
			if err := AppendRuntimeContext(ctx, sess, conv, dyn, today); err != nil {
				return wfcli.HeadlessResponse{}, err
			}
		}
	}
	comp := compactor(running)
	wireRuntimeState(running, comp)
	turnCtx := &wfcore.TurnCtx{
		SessionID: req.SessionID,
		Chain:     "run",
		System:    []byte(system),
		Model:     model,
		MaxTurns:  req.MaxTurns,
		Retries:   req.Retries,
		Log:       sess.ConversationLog(conv),
		Compactor: comp,
		Meter:     meter(running),
		Telemetry: telemetry(running),
		Counter:   counter(running),
		OnRequest: func(r *wfcore.Request) {
			snap, serr := wfcontinue.SnapshotOf(r)
			if serr == nil {
				_ = wfcontinue.SaveSnapshot(ctx, sess, conv, snap)
			}
		},
		TodoGate:    buildTodoNudger(running, os.Getenv("WF_CONFIG")),
		ModelHook:   hooksModel(hooksEngine),
		CompactHook: hooksCompact(hooksEngine),
	}
	out, err := runWithStopHooks(ctx, engine, sess, conv, turnCtx, hooksEngine)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	// The turn committed durable entries, so the snapshot is no longer
	// resendable.
	_ = wfcontinue.MarkCommitted(ctx, sess, conv)
	// Push the session row into the search index now instead of waiting for the
	// next `wf search` reconcile.
	if idx, ok := wfcore.Get[*wfsessearch.Index](running.Ctx(wfsessearch.PluginID)); ok {
		_ = idx.ReindexSession(ctx, req.SessionID)
	}
	resp := wfcli.HeadlessResponse{
		Exit: out.Reason.Kind, Usage: toHeadless(out.Usage),
		AskedUser: askedSince(sess, conv, userEntry),
	}
	if req.Plan {
		approved := gate.State() == wfplan.PlanApproved
		resp.PlanApproved = &approved
	}
	return resp, nil
}

// compactor returns the context.compact service, or nil when it is disabled.
func compactor(running *wfcore.Running) wfcore.Compactor {
	cx := running.Ctx(wfcontext.PluginID)
	if cx == nil {
		return nil
	}
	c, _ := wfcore.Get[wfcore.Compactor](cx)
	return c
}

// wireRuntimeState installs a live-state provider on the compactor so a
// post-compaction view reminds the model of work that is still in flight:
// running background jobs, open todos and running subagents. Without it the
// model forgets them after compaction and either duplicates work or never polls.
func wireRuntimeState(running *wfcore.Running, comp wfcore.Compactor) {
	rc, ok := comp.(wfcore.RuntimeStateCompactor)
	if !ok {
		return
	}
	rc.SetRuntimeState(func() wfcore.RuntimeState {
		var st wfcore.RuntimeState
		if cx := running.Ctx(wfshell.PluginID); cx != nil {
			if svc, ok := wfcore.Get[*wfshell.Service](cx); ok && svc != nil {
				for _, j := range svc.Jobs() {
					if j.State != wfshell.JobRunning && j.State != wfshell.JobStopping {
						continue
					}
					line := string(j.ID)
					if j.Command != "" {
						line += ": " + j.Command
					}
					st.Jobs = append(st.Jobs, line)
				}
			}
		}
		if cx := running.Ctx(wfplan.PluginID); cx != nil {
			if ts, ok := wfcore.Get[*wfplan.TodoService](cx); ok && ts != nil {
				for _, t := range ts.Items() {
					if t.Status == wfplan.TodoPending || t.Status == wfplan.TodoInProgress {
						st.Todos = append(st.Todos, "["+string(t.Status)+"] "+t.Content)
					}
				}
			}
		}
		if cx := running.Ctx(wfsubagent.PluginID); cx != nil {
			if rt, ok := wfcore.Get[*wfsubagent.Runtime](cx); ok && rt != nil {
				for _, info := range rt.List() {
					if info.Done {
						continue
					}
					line := info.ID
					if info.Kind != "" {
						line += " (" + string(info.Kind) + ")"
					}
					st.Subagents = append(st.Subagents, line)
				}
			}
		}
		return st
	})
}

// telemetry returns the core.telemetry sink, or nil when it is disabled.
func telemetry(running *wfcore.Running) wfcore.TelemetrySink {
	cx := running.Ctx(wftelemetry.PluginID)
	if cx == nil {
		return nil
	}
	t, _ := wfcore.Get[wfcore.TelemetrySink](cx)
	return t
}

// meter returns the context.tokens service, or nil when it is disabled.
func meter(running *wfcore.Running) wfcore.TokenMeter {
	cx := running.Ctx(tokens.PluginID)
	if cx == nil {
		return nil
	}
	m, _ := wfcore.Get[wfcore.TokenMeter](cx)
	return m
}

// counter returns the exact prompt counter when the provider exposes one.
func counter(running *wfcore.Running) wfcore.TokenCounter {
	cx := running.Ctx(wfprovider.PluginID)
	if cx == nil {
		return nil
	}
	p, _ := wfcore.Get[wfcore.Provider](cx)
	c, _ := p.(wfcore.TokenCounter)
	return c
}

// planGate returns the gate from the graph.
func planGate(running *wfcore.Running) (*wfplan.Gate, error) {
	cx := running.Ctx(wfplan.PluginID)
	if cx == nil {
		return nil, &wfcore.WFError{Code: wfcore.WF1005, Op: "plugin_unavailable",
			Msg: string(wfplan.PluginID) + " is not in the resolved graph", Hint: "enable tool.todo for --plan"}
	}
	g, ok := wfcore.Get[*wfplan.Gate](cx)
	if !ok {
		return nil, &wfcore.WFError{Code: wfcore.WF1005, Op: "service_missing",
			Msg: "tool.todo did not provide its plan gate"}
	}
	return g, nil
}

// seedPlanFile creates the plan artifact the gate validates.
func seedPlanFile(path, goal string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body := "# Plan\n\nStatus: planning\nGoal: " + goal + "\n\n## Steps\n\n- [ ] ...\n\n## Files to change\n\n## Risks\n\n## Open questions\n"
	return os.WriteFile(path, []byte(body), 0o644)
}

func service[T any](running *wfcore.Running, id wfcore.PluginID) (T, error) {
	var zero T
	cx := running.Ctx(id)
	if cx == nil {
		return zero, &wfcore.WFError{Code: wfcore.WF1005, Op: "plugin_unavailable",
			Msg: string(id) + " is not in the resolved graph"}
	}
	v, ok := wfcore.Get[T](cx)
	if !ok {
		return zero, &wfcore.WFError{Code: wfcore.WF1005, Op: "service_missing",
			Msg: string(id) + " did not provide its service"}
	}
	return v, nil
}

// enabledPlugins honours [plugins] in WF_CONFIG, defaulting to the headless
// preset so a provider-only config still runs.
func enabledPlugins() *wfcore.EnabledPlugins {
	ep := &wfcore.EnabledPlugins{Preset: Preset}
	path := os.Getenv("WF_CONFIG")
	if path == "" {
		return ep
	}
	loaded, err := wfcli.LoadEnabledPlugins(path)
	if err != nil {
		return ep
	}
	if loaded.Preset != "" {
		return loaded
	}
	loaded.Preset = Preset
	return loaded
}

// resolveModel picks the model from the flag, then the provider config.
func resolveModel(flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	path := os.Getenv("WF_CONFIG")
	if path == "" {
		return "", &wfcore.WFError{Code: wfcore.WF2006, Op: "no_model",
			Msg: "no model selected", Hint: "pass --model or configure provider.goai in WF_CONFIG"}
	}
	cfg, err := wfprovider.LoadProviderConfig(path)
	if err != nil {
		return "", err
	}
	if cfg.DefaultModel != "" {
		return cfg.DefaultModel, nil
	}
	for name, spec := range cfg.Providers {
		if spec.Model != "" {
			return spec.Model, nil
		}
		_ = name
	}
	return "", &wfcore.WFError{Code: wfcore.WF2006, Op: "no_model",
		Msg:  "provider config has no default_model and no provider model",
		Hint: "set default_model or a providers.<name>.model in WF_CONFIG"}
}

func toHeadless(u wfcore.Usage) wfheadless.Usage {
	return wfheadless.Usage{
		InputTokens:  u.InputTokens,
		OutputTokens: u.OutputTokens,
		TotalTokens:  u.TotalTokens,
		CachedTokens: u.CacheReadTokens + u.CacheWriteTokens,
	}
}

// workspace returns the sandbox override or the process working directory.
func workspace() string {
	if ws := os.Getenv("WF_WORKSPACE"); ws != "" {
		return ws
	}
	ws, _ := os.Getwd()
	return ws
}

// NewSessionID returns a sortable id for runs without --session-id.
func NewSessionID() string {
	return fmt.Sprintf("sess-%d", time.Now().UTC().UnixNano())
}

// commitResendToolBatch records the assistant tool-call message and executes
// the batch, so a redelivered turn behaves like a normal one.
func commitResendToolBatch(ctx context.Context, running *wfcore.Running, sess *wfdurable.Session,
	conv wfdurable.ConversationID, text string, calls []message.ItemToolCall) error {
	model := make([]message.Message, 0, len(calls)+1)
	model = append(model, message.ItemAssistant{
		Content: []message.AssistantBlock{{Type: "text", Text: text}}, Stop: message.StopToolUse, Gen: 1,
	})
	for _, c := range calls {
		model = append(model, c)
	}
	if _, err := sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindAssistant, 1, model, nil)
		return nil
	}); err != nil {
		return err
	}
	cx := running.Ctx(wftool.PluginID)
	reg, ok := wfcore.Get[wfcore.ToolRegistry](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF5407, Op: "no_resend",
			Msg: "tool registry is unavailable for a redelivered tool batch"}
	}
	tcalls := make([]wfcore.ToolCall, len(calls))
	for i, c := range calls {
		tcalls[i] = wfcore.ToolCall{ID: c.ID, Name: c.Name, Args: c.Arguments, Index: i}
	}
	trs, err := reg.ExecuteBatch(ctx, tcalls)
	if err != nil {
		return err
	}
	out := make([]message.Message, len(trs))
	for i, tr := range trs {
		out[i] = message.ItemToolResult{ID: calls[i].ID, IsError: tr.IsError,
			Content: []message.Content{{Type: "text", Text: tr.Content}}, Gen: 1}
	}
	_, err = sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindToolResult, 1, out, nil)
		return nil
	})
	return err
}

// askedSince reports whether a tool named ask_user ran after entry.
func askedSince(sess *wfdurable.Session, conv wfdurable.ConversationID, entry wfdurable.EntryID) bool {
	for _, e := range sess.Entries(conv) {
		if e.ID <= entry {
			continue
		}
		for _, m := range e.Model {
			if c, ok := m.(message.ItemToolCall); ok && c.Name == "ask_user" {
				return true
			}
		}
	}
	return false
}

func addUsageLocal(a, b wfcore.Usage) wfcore.Usage {
	return wfcore.Usage{
		InputTokens: a.InputTokens + b.InputTokens, OutputTokens: a.OutputTokens + b.OutputTokens,
		TotalTokens: a.TotalTokens + b.TotalTokens, ReasoningTokens: a.ReasoningTokens + b.ReasoningTokens,
		CacheReadTokens:  a.CacheReadTokens + b.CacheReadTokens,
		CacheWriteTokens: a.CacheWriteTokens + b.CacheWriteTokens,
	}
}

// resendLast redelivers the recorded request without appending any message.
// It is the tier-0 continue path: the snapshot must be uncommitted, retryable
// and still present in the session.
func resendLast(ctx context.Context, running *wfcore.Running, sess *wfdurable.Session, conv wfdurable.ConversationID) (wfcli.HeadlessResponse, error) {
	snap, ok, err := wfcontinue.LoadSnapshot(sess, conv)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	if !ok || snap.CommittedProgress || !snap.Retryable {
		return wfcli.HeadlessResponse{}, &wfcore.WFError{Code: wfcore.WF5407, Op: "no_resend",
			Msg: "no resendable request snapshot"}
	}
	req, err := wfcontinue.RequestOf(snap)
	if err != nil {
		return wfcli.HeadlessResponse{}, &wfcore.WFError{Code: wfcore.WF5407, Op: "no_resend",
			Msg: "snapshot body is unreadable"}
	}
	cx := running.Ctx(wfprovider.PluginID)
	prov, ok := wfcore.Get[wfcore.Provider](cx)
	if !ok {
		return wfcli.HeadlessResponse{}, &wfcore.WFError{Code: wfcore.WF1005, Op: "plugin_unavailable",
			Msg: "provider is not available"}
	}
	stream, err := prov.Stream(ctx, req)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	var usage wfcore.Usage
	var text string
	var calls []message.ItemToolCall
	for {
		d, more, nerr := stream.Next()
		if nerr != nil {
			return wfcli.HeadlessResponse{}, nerr
		}
		if !more {
			break
		}
		if d.Usage != nil {
			usage = addUsageLocal(usage, *d.Usage)
		}
		text += d.Text
		if d.ToolCall != nil {
			calls = append(calls, *d.ToolCall)
		}
	}
	if len(calls) > 0 {
		if err := commitResendToolBatch(ctx, running, sess, conv, text, calls); err != nil {
			return wfcli.HeadlessResponse{}, err
		}
	}
	_ = wfcontinue.MarkCommitted(ctx, sess, conv)
	return wfcli.HeadlessResponse{Exit: wfcore.ExitStop, Usage: toHeadless(usage)}, nil
}
