package wfrewind

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

type rewindPlugin struct{ s *Store }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&rewindPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &rewindPlugin{} },
	})
}

func (p *rewindPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindRewindStore,
		Features: wfcore.CapFSRead | wfcore.CapFSWrite,
		Requires: []wfcore.PluginID{"session.sqlite"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *rewindPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	// Checkpoints are keyed by user entry id, which is per-conversation, so the
	// shadow repo must be scoped to this session. The session id comes from the
	// runtime Scope (0806), never from the process environment.
	cfg.Session = wfcore.ScopeString(cx.Context(), wfcore.ScopeSessionID, "WF_SESSION_ID")
	if cfg.Session == "" {
		cfg.Session = "root"
	}
	workdir := wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if workdir == "" {
		workdir, _ = os.Getwd()
	}
	s, err := Open(cfg, workdir)
	if err != nil {
		return err
	}
	if sess, ok := wfcore.Get[*wfdurable.Session](cx); ok {
		s.AttachSession(sess, wfdurable.RootConversationID)
	}
	p.s = s
	wfcore.Provide[*Store](cx, s)
	return nil
}

func (p *rewindPlugin) Shutdown() {
	if p.s != nil {
		p.s.Close()
	}
}
