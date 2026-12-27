package wfcontext

import (
	"context"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfoutput"
	"github.com/crayonlu/wonderful/internal/wfredact"
)

// PluginID is the built-in compaction plugin id.
const PluginID wfcore.PluginID = "context.compact"

type compactPlugin struct{ c *Compactor }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&compactPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &compactPlugin{} },
	})
}

func (p *compactPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindContextEngine,
		// The summariser needs the provider at Init time to build its request.
		Requires: []wfcore.PluginID{"provider.goai"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *compactPlugin) Init(cx *wfcore.PluginCtx) error {
	path := wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG")
	cfg, err := LoadConfig(path)
	if err != nil {
		return err
	}
	var sum Summarizer
	if provider, ok := wfcore.Get[wfcore.Provider](cx); ok {
		model := cfg.SummaryModel
		if model == "" {
			model = providerDefaultModel(path)
		}
		if model != "" {
			sum = &ProviderSummarizer{
				P: provider, Model: model,
				MaxTokens: cfg.MaxSummaryTokens,
				Timeout:   time.Duration(cfg.SummaryTimeoutSecs) * time.Second,
			}
		}
	}
	p.c = New(cfg, Estimator{}, sum)
	// tool.output may initialise after this plugin, so resolve it lazily.
	p.c.SetSpiller(lazySpiller{cx: cx})
	// redact.default initialises after context.compact in the shipped graph
	// (see `wf plugins graph`), so the choke point must be resolved at write
	// time, not here. Redaction is optional: a disabled redactor yields identity.
	p.c.SetRedactorResolver(func() func(string) string {
		red, ok := wfcore.Get[*wfredact.Redactor](cx)
		if !ok || red == nil || red.Disabled() {
			return nil
		}
		return red.Redact
	})
	// context.tokens may also initialise later: resolve the meter lazily so the
	// trigger sees the provider-visible occupancy (system + tools + messages).
	p.c.SetProjection(func(msgs []message.Message) (int, bool) {
		tm, ok := wfcore.Get[wfcore.TokenMeter](cx)
		if !ok || tm == nil {
			return 0, false
		}
		return int(tm.Projected(msgs, "").Tokens), true
	})
	wfcore.Provide[wfcore.Compactor](cx, p.c)
	wfcore.Provide[*Compactor](cx, p.c)
	return nil
}

func (p *compactPlugin) Shutdown() {}

// lazySpiller adapts tool.output's shaping service to L0. It looks the service
// up on each call because plugin init order is not guaranteed.
type lazySpiller struct{ cx *wfcore.PluginCtx }

func (l lazySpiller) Spill(ctx context.Context, tool, content string) (string, bool) {
	s, ok := wfcore.Get[*wfoutput.Service](l.cx)
	if !ok {
		return "", false
	}
	shaped := s.Shape(ctx, tool, content)
	if shaped.Spill == nil {
		return "", false
	}
	return shaped.ModelText, true
}
