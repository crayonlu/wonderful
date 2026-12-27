package wfrun

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfplan"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wfrewind"
	"github.com/crayonlu/wonderful/internal/wfshell"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
)

// Neutral interaction DTOs so hosts (server) never need to import wfask or
// wfapproval to satisfy the seam callback types (ADR 0010 / issue 0804).
type AskOptionView struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type AskQuestionView struct {
	ID          string          `json:"id"`
	Header      string          `json:"header,omitempty"`
	Question    string          `json:"question"`
	Options     []AskOptionView `json:"options,omitempty"`
	MultiSelect bool            `json:"multi_select,omitempty"`
	AllowCustom bool            `json:"allow_custom,omitempty"`
}

type AskAnswerView struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected,omitempty"`
	Custom   *string  `json:"custom,omitempty"`
}

type AskOutcomeView struct {
	Outcome   string          `json:"outcome"` // answered | cancelled | timed_out | no_response
	Answers   []AskAnswerView `json:"answers,omitempty"`
	Reason    string          `json:"reason,omitempty"`
	Policy    string          `json:"policy,omitempty"`
	TimeoutMs uint64          `json:"timeout_ms,omitempty"`
}

// SetInteractivePending is an explicit callback for approval/ask bridges to
// mark the session as awaiting human input (NeedsInput).
func (r *runtime) SetInteractivePending(pending bool) {
	if pending {
		r.setState(RuntimeNeedsInput)
	} else {
		r.stateMu.Lock()
		if r.state != RuntimeClosed {
			r.state = RuntimeRunning
		}
		r.stateMu.Unlock()
	}
}

func (r *runtime) OnInterrupt(fn func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onInterrupt = append(r.onInterrupt, fn)
}

// RunWithRequest runs one full HeadlessRequest (preserving CLI-only fields).
func (r *runtime) Steer(ctx context.Context, text string) error {
	if _, err := r.sess.AppendUserMessage(ctx, wfdurable.RootConversationID, message.ItemUser{
		Gen: 1, Content: []message.Content{{Type: "text", Text: text}},
	}); err != nil {
		return err
	}
	err := r.engine.Steer(ctx, r.chain, []message.Message{message.ItemUser{
		Gen: 1, Content: []message.Content{{Type: "text", Text: text}},
	}})
	if wfcore.CodeOf(err) == wfcore.WF9004 {
		return nil // idle chain: message is already durable for the next turn
	}
	return err
}

func (r *runtime) FollowUp(ctx context.Context, text string) error {
	if _, err := r.sess.AppendUserMessage(ctx, wfdurable.RootConversationID, message.ItemUser{
		Gen: 1, Content: []message.Content{{Type: "text", Text: text}},
	}); err != nil {
		return err
	}
	err := r.engine.FollowUp(ctx, r.chain, []message.Message{message.ItemUser{
		Gen: 1, Content: []message.Content{{Type: "text", Text: text}},
	}})
	if wfcore.CodeOf(err) == wfcore.WF9004 {
		return nil
	}
	return err
}

func (r *runtime) Interrupt(ctx context.Context) error {
	r.stateMu.RLock()
	cancel := r.cancelTurn
	r.stateMu.RUnlock()
	err := r.engine.Interrupt(ctx, r.chain, wfcore.Cause{Kind: "interrupt", Msg: "interrupted by session"})
	if cancel != nil {
		cancel()
	}
	for _, fn := range r.interruptHooks() {
		fn()
	}
	if wfcore.CodeOf(err) == wfcore.WF9004 {
		return nil
	}
	return err
}

func (r *runtime) interruptHooks() []func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]func(){}, r.onInterrupt...)
}

func (r *runtime) Compact(ctx context.Context, instructions string) error {
	if r.comp == nil {
		return &wfcore.WFError{Code: wfcore.WF8103, Op: "context.compact", Msg: "compactor is not enabled"}
	}
	conv := wfdurable.RootConversationID
	log := r.sess.ConversationLog(conv)
	if err := log.Recover(); err != nil {
		return err
	}
	msgs, err := log.Messages()
	if err != nil {
		return err
	}
	out, err := r.comp.Compact(ctx, msgs)
	if err != nil {
		return err
	}
	if out != nil && out.Event != nil {
		if err := log.RecordCompaction(log.NextGeneration(), *out.Event); err != nil {
			return err
		}
	}
	return nil
}

func (r *runtime) BindControlSeams(cx *wfcontrol.ControlCtx) {
	if cx == nil {
		return
	}
	cx.Session = r.sess
	cx.Conv = wfdurable.RootConversationID
	cx.ConfigPath = r.cfgPath
	cx.Caps = cx.Caps | wfcore.CapProcSpawn | wfcore.CapFSWrite
	// 0846: expose the resolved runtime model and config/env catalogue to
	// model.list through the explicit control seam.
	cx.Models = func() []string {
		sessionModel := ""
		if st, err := wfcontrol.StoredStateIfSession(cx); err == nil {
			sessionModel = st.Model
		}
		return wfprovider.AvailableModels(r.cfgPath, r.model, sessionModel, os.Getenv)
	}
	cx.Turn = func(c context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
		var in struct {
			Prompt string `json:"prompt"`
			Text   string `json:"text"`
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(args, &in)
		switch op {
		case "turn.submit":
			res, err := r.SubmitPrompt(c, in.Prompt, nil)
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"exit": string(res.Exit)})
		case "turn.steer":
			return json.RawMessage(`{"ok":true}`), r.Steer(c, in.Text)
		case "turn.follow_up":
			return json.RawMessage(`{"ok":true}`), r.FollowUp(c, in.Text)
		case "turn.interrupt":
			return json.RawMessage(`{"ok":true}`), r.Interrupt(c)
		}
		return nil, &wfcore.WFError{Code: wfcore.WF8101, Op: op, Msg: "unknown turn op"}
	}
	cx.Compact = func(c context.Context) (json.RawMessage, error) {
		if err := r.Compact(c, ""); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"compacted":true}`), nil
	}
	cx.Plan = func(c context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
		g := r.PlanGate()
		if g == nil {
			return nil, &wfcore.WFError{Code: wfcore.WF8103, Op: op, Msg: "plan gate is not in the resolved graph"}
		}
		switch op {
		case "plan.enter":
			var in struct {
				Goal string `json:"goal"`
			}
			_ = json.Unmarshal(args, &in)
			goal := strings.TrimSpace(in.Goal)
			if goal == "" {
				goal = "plan"
			}
			if g.State() == wfplan.PlanOff {
				if err := g.Enter(goal); err != nil {
					return nil, err
				}
				if err := seedPlanFile(g.PlanFile(), goal); err != nil {
					return nil, err
				}
			}
			r.planMode = true
			return json.Marshal(map[string]any{"state": string(g.State()), "planFile": g.PlanFile()})
		case "plan.view":
			b, _ := os.ReadFile(g.PlanFile())
			return json.Marshal(map[string]any{"state": string(g.State()), "planFile": g.PlanFile(), "plan": string(b)})
		}
		return nil, &wfcore.WFError{Code: wfcore.WF8101, Op: op, Msg: "unknown plan op"}
	}
}

// RewindStore returns the session's shadow-git rewind store (nil when the
// rewind.shadowgit plugin is not in the resolved graph).
func (r *runtime) RewindStore() *wfrewind.Store {
	cx := r.running.Ctx(wfrewind.PluginID)
	if cx == nil {
		return nil
	}
	st, _ := wfcore.Get[*wfrewind.Store](cx)
	return st
}

// ReloadFromDurable re-derives the conversation view from the durable log so a
// host can pick up a conversation rewind before the next turn.
func (r *runtime) ReloadFromDurable(ctx context.Context) error {
	if r.sess == nil {
		return nil
	}
	log := r.sess.ConversationLog(wfdurable.RootConversationID)
	return log.Recover()
}

type askHandlerFunc func(ctx context.Context, qs []wfask.Question) (wfask.AskOutcome, error)

func (f askHandlerFunc) Ask(ctx context.Context, qs []wfask.Question) (wfask.AskOutcome, error) {
	return f(ctx, qs)
}

// ActiveJobs counts running background shell jobs plus running subagents so
// the server roster can classify a session as Working without scanning OS
// process tables (0812). Implemented via optional WorkInformer interface.
func (r *runtime) ActiveJobs() int {
	n := 0
	if cx := r.running.Ctx(wfshell.PluginID); cx != nil {
		if svc, ok := wfcore.Get[*wfshell.Service](cx); ok && svc != nil {
			for _, j := range svc.Jobs() {
				if j.State == wfshell.JobRunning || j.State == wfshell.JobStopping {
					n++
				}
			}
		}
	}
	if cx := r.running.Ctx(wfsubagent.PluginID); cx != nil {
		if rtSub, ok := wfcore.Get[*wfsubagent.Runtime](cx); ok && rtSub != nil {
			for _, info := range rtSub.List() {
				if !info.Done {
					n++
				}
			}
		}
	}
	return n
}

// LastText returns the most recent assistant text from the durable log (used
// by roster LastTurnSummary).
func (r *runtime) LastAssistantSummary() string {
	entries := r.sess.Entries(wfdurable.RootConversationID)
	for i := len(entries) - 1; i >= 0; i-- {
		for _, m := range entries[i].Model {
			if a, ok := m.(message.ItemAssistant); ok {
				for _, b := range a.Content {
					if b.Text != "" {
						s := b.Text
						if len(s) > 200 {
							s = s[:200]
						}
						return s
					}
				}
			}
		}
	}
	return ""
}

// ToolInvoker is the explicit seam that lets a host invoke a registered tool on
// an existing session graph without importing any plugin package.
type ToolInvoker interface {
	InvokeTool(ctx context.Context, name string, args json.RawMessage) (*wfcore.ToolResult, error)
}

// InvokeTool runs one registered tool inside this session's graph.
func (r *runtime) InvokeTool(ctx context.Context, name string, args json.RawMessage) (*wfcore.ToolResult, error) {
	reg, ok := wfcore.Get[wfcore.ToolRegistry](r.running.Ctx("tool.registry"))
	if !ok || reg == nil {
		return nil, &wfcore.WFError{Code: wfcore.WF1005, Op: "tool_registry",
			Msg: "tool.registry is not in the resolved graph"}
	}
	res, err := reg.ExecuteBatch(ctx, []wfcore.ToolCall{{ID: "host-call", Name: name, Args: args, Index: 0}})
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_invoke", Msg: "no result for " + name}
	}
	out := res[0]
	return &out, nil
}
