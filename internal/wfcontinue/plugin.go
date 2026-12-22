package wfcontinue

import (
	"context"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in continue skill id.
const PluginID wfcore.PluginID = "continue"

// Service is the skill source; the resolver itself is a pure function set.
type Service struct{}

// Discover exposes the built-in `continue` skill.
func (s *Service) Discover(context.Context) ([]wfcore.Skill, error) {
	return []wfcore.Skill{{Name: "continue"}}, nil
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{ID: PluginID, Version: "0.0.0", Kind: wfcore.KindSkillSource, ABI: wfcore.PluginABI}
		},
		New: func() wfcore.Plugin { return &plugin{} },
	})
}

type plugin struct{}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{ID: PluginID, Version: "0.0.0", Kind: wfcore.KindSkillSource, ABI: wfcore.PluginABI}
}

func (p *plugin) Init(cx *wfcore.PluginCtx) error {
	wfcore.Provide[wfcore.SkillSource](cx, &Service{})
	return nil
}

func (p *plugin) Shutdown() {}
