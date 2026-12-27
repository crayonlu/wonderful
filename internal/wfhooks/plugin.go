package wfhooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in Claude-compatible hooks plugin.
const PluginID wfcore.PluginID = "hooks.claude-compat"

type hooksPlugin struct {
	dispatcher *Dispatcher
	sessionID  string
	workspace  string
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&hooksPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &hooksPlugin{} },
	})
}

func (p *hooksPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindHook,
		Requires: []wfcore.PluginID{"tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

// ConfigSources lists the files hooks are read from, in order. WF_HOOKS_CONFIG
// (a path list) wins so tests and CI stay hermetic.
func ConfigSources() []string {
	return ConfigSourcesFor(context.Background())
}

// ConfigSourcesFor resolves hook sources with the session's Scope config path.
func ConfigSourcesFor(ctx context.Context) []string {
	if v := os.Getenv("WF_HOOKS_CONFIG"); v != "" {
		return filepath.SplitList(v)
	}
	var out []string
	if p := wfcore.ScopeString(ctx, wfcore.ScopeConfigPath, "WF_CONFIG"); p != "" {
		out = append(out, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".claude", "settings.json"))
	}
	// Project hooks are a project resource: they load only after trust (0602).
	if trustProject() {
		if cwd, err := os.Getwd(); err == nil {
			out = append(out, filepath.Join(cwd, ".claude", "settings.json"))
		}
	}
	return out
}

func trustProject() bool {
	v := os.Getenv("WF_TRUST_PROJECT")
	return v == "1" || v == "true"
}

func (p *hooksPlugin) Init(cx *wfcore.PluginCtx) error {
	p.sessionID = wfcore.ScopeString(cx.Context(), wfcore.ScopeSessionID, "WF_SESSION_ID")
	p.workspace = wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if p.workspace == "" {
		p.workspace, _ = os.Getwd()
	}
	hooks, skipped, err := LoadSources(ConfigSourcesFor(cx.Context())...)
	if err != nil {
		return err
	}
	p.dispatcher = New(hooks)
	if bus, ok := wfcore.Get[*wfcore.EventBus](cx); ok {
		p.dispatcher.Observer = func(ev wfcore.CapabilityEvent) { bus.PublishCapability(ev) }
	}
	for _, name := range skipped {
		// Forward compatibility: report the ignored event instead of failing the
		// whole run because a foreign config mentions an event we do not know.
		if p.dispatcher.Observer != nil {
			p.dispatcher.Observer(wfcore.HookFailed{Event: name, Hook: "config", Reason: "unknown event ignored"})
		}
	}
	if reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx); ok {
		if setter, ok := reg.(wfcore.ToolHookSetter); ok {
			setter.SetPreTool(p.preTool)
			setter.AddPostTool(p.postTool)
		}
	}
	wfcore.Provide[*Dispatcher](cx, p.dispatcher)
	return nil
}

func (p *hooksPlugin) Shutdown() {}

func (p *hooksPlugin) preTool(ctx context.Context, call wfcore.ToolCall) (json.RawMessage, error) {
	out := p.dispatcher.Run(ctx, &Event{
		Name: PreToolUse, ToolName: call.Name, ToolInput: call.Args,
		SessionID: p.sessionID, Cwd: p.cwd(),
	})
	if out.Decision == Deny {
		return nil, &wfcore.WFError{Code: wfcore.WF6403, Op: "hook_denied",
			Msg: "PreToolUse denied " + call.Name, Hint: out.Reason}
	}
	if len(out.UpdatedInput) > 0 {
		return out.UpdatedInput, nil
	}
	return nil, nil
}

func (p *hooksPlugin) postTool(ctx context.Context, call wfcore.ToolCall, res *wfcore.ToolResult) *wfcore.ToolResult {
	if res == nil {
		return nil
	}
	// A failed tool call is PostToolUseFailure; a successful one is PostToolUse
	// (BF-0601-EVENTS). Both are advisory: their context is appended below.
	name := PostToolUse
	if res.IsError {
		name = PostToolUseFailure
	}
	out := p.dispatcher.Run(ctx, &Event{
		Name: name, ToolName: call.Name, ToolInput: call.Args,
		ToolOutput: res.Content, SessionID: p.sessionID, Cwd: p.cwd(),
	})
	if len(out.AdditionalContext) == 0 {
		return nil
	}
	for _, extra := range out.AdditionalContext {
		res.Content += "\n\n[hook] " + extra
	}
	return res
}

func (p *hooksPlugin) cwd() string {
	if p.workspace != "" {
		return p.workspace
	}
	d, _ := os.Getwd()
	return d
}
