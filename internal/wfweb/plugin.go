package wfweb

import (
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in web plugin id.
const PluginID wfcore.PluginID = "tool.web"

type webPlugin struct {
	fetcher *Fetcher
	search  *SearchService
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&webPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &webPlugin{} },
	})
}

func (p *webPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Features:    wfcore.CapNetEgress | wfcore.CapSecrets,
		Permissions: wfcore.Permissions{NetHosts: []string{"*"}},
		Requires:    []wfcore.PluginID{"tool.registry"},
		ABI:         wfcore.PluginABI,
	}
}

func (p *webPlugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_registry_missing",
			Msg: "tool.web requires tool.registry"}
	}
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	p.fetcher = NewFetcher(*cfg)
	if err := reg.Register("web_fetch", FetchTool{F: p.fetcher}); err != nil {
		return err
	}
	if len(cfg.Search.Providers) > 0 {
		p.search = NewSearchService(cfg.Search, func() wfcore.CredentialStore {
			store, _ := wfcore.Get[wfcore.CredentialStore](cx)
			return store
		})
		if err := reg.Register("web_search", SearchTool{S: p.search, Names: p.search.Names()}); err != nil {
			return err
		}
	}
	wfcore.Provide[*Fetcher](cx, p.fetcher)
	wfcore.Provide[*Config](cx, cfg)
	return nil
}

func (p *webPlugin) Shutdown() {}
