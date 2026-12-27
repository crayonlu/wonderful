package wfask

import (
	"os"
	"strconv"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in ask plugin id.
const PluginID wfcore.PluginID = "tool.ask"

type askPlugin struct{ svc *Service }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&askPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &askPlugin{} },
	})
}

func (p *askPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Requires: []wfcore.PluginID{"tool.registry"}, ABI: wfcore.PluginABI,
	}
}

func (p *askPlugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_registry_missing", Msg: "tool.ask requires tool.registry"}
	}
	cfg := Config{HeadlessPolicy: HeadlessPolicy(os.Getenv("WF_ASK_HEADLESS_POLICY"))}
	if v := os.Getenv("WF_ASK_HEADLESS_TIMEOUT_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.HeadlessTimeout = time.Duration(n) * time.Millisecond
		}
	}
	if v := os.Getenv("WF_ASK_INTERACTIVE_TIMEOUT_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.InteractiveTimeout = time.Duration(n) * time.Millisecond
		}
	}
	var handler Handler
	if h, ok := wfcore.ScopeValue[Handler](cx.Context(), ScopeAskHandler); ok {
		handler = h
	}
	p.svc = New(cfg, handler)
	if err := reg.Register("ask_user", AskTool{S: p.svc}); err != nil {
		return err
	}
	wfcore.Provide[*Service](cx, p.svc)
	return nil
}

func (p *askPlugin) Shutdown() {}
