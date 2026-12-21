// Package wfrun wires `wf run` to the real plugin graph: it boots the
// headless preset, appends the prompt to the durable conversation, drives one
// engine turn, and reports the typed outcome.
package wfrun

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// Preset is the plugin set `wf run` boots.
const Preset = "headless"

// DefaultSystemPrompt is the minimal system prompt until 0205 owns assembly.
const DefaultSystemPrompt = "You are wonderful, a headless coding agent. Use the provided tools when they help. Answer concisely."

// Run implements the headless runner seam.
func Run(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
	if req.Prompt == "" {
		return wfcli.HeadlessResponse{}, &wfcore.WFError{
			Code: wfcore.WF8003, Op: "missing_prompt", Msg: "--prompt is required",
			Hint: "pass --prompt \"...\"",
		}
	}
	model, err := resolveModel(req.Model)
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	// session.sqlite reads its root id from the environment (0002 will replace
	// this); honouring --session-id here makes repeated runs resume the same
	// conversation.
	if req.SessionID != "" && os.Getenv("WF_SESSION_ID") == "" {
		os.Setenv("WF_SESSION_ID", req.SessionID)
	}

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: Preset})
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	running, err := g.Instantiate()
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	defer running.Shutdown()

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

	conv := wfdurable.RootConversationID
	if _, err := sess.AppendUser(ctx, conv, req.Prompt); err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	out, err := engine.RunTurn(ctx, &wfcore.TurnCtx{
		SessionID: req.SessionID,
		Chain:     "run",
		System:    []byte(DefaultSystemPrompt),
		Model:     model,
		MaxTurns:  req.MaxTurns,
		Retries:   req.Retries,
		Log:       sess.ConversationLog(conv),
	})
	if err != nil {
		return wfcli.HeadlessResponse{}, err
	}
	return wfcli.HeadlessResponse{Exit: out.Reason.Kind, Usage: toHeadless(out.Usage)}, nil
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

// NewSessionID returns a sortable id for runs without --session-id.
func NewSessionID() string {
	return fmt.Sprintf("sess-%d", time.Now().UTC().UnixNano())
}
