package wfsessearch

import (
	"context"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in session search plugin id.
const PluginID wfcore.PluginID = "memory.search"

type searchPlugin struct{ idx *Index }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&searchPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &searchPlugin{} },
	})
}

func (p *searchPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindMemorySearch,
		ABI: wfcore.PluginABI,
	}
}

func (p *searchPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	idx, err := Open(cfg)
	if err != nil {
		return err
	}
	p.idx = idx
	wfcore.Provide[wfcore.SessionSearch](cx, idx)
	wfcore.Provide[*Index](cx, idx)
	return nil
}

func (p *searchPlugin) Shutdown() {
	if p.idx != nil {
		_ = p.idx.Close()
	}
}

// SearchSessions implements wfcore.SessionSearch.
func (x *Index) SearchSessions(ctx context.Context, q wfcore.SessionQuery) ([]wfcore.SessionHit, error) {
	return x.Search(ctx, q)
}

// ReindexSessions implements wfcore.SessionSearch.
func (x *Index) ReindexSessions(ctx context.Context) (wfcore.SessionReindexReport, error) {
	return x.Reindex(ctx)
}
