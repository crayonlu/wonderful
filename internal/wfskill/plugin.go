package wfskill

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprompt"
)

type skillPlugin struct {
	store *Store
	cwd   string
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&skillPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &skillPlugin{} },
	})
}

func (p *skillPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindSkillSource,
		Features: wfcore.CapFSRead,
		Requires: []wfcore.PluginID{"tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *skillPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	// The workspace, not the process cwd, is the project root for a harness.
	p.cwd = wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if p.cwd == "" {
		p.cwd, _ = os.Getwd()
	}
	p.store = Open(cfg, p.cwd)
	if reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx); ok {
		if err := reg.Register(ToolName, Tool{S: p.store}); err != nil {
			return err
		}
	}
	// The prompt assembler reads the process-wide factory list on every assemble,
	// so registration order between context.prompt and skills.md does not matter.
	wfprompt.RegisterFactory(PromptFactory(p.store))
	wfcore.Provide[*Store](cx, p.store)
	return nil
}

func (p *skillPlugin) Shutdown() {}

// Source returns the store for callers that already hold the plugin.
func (p *skillPlugin) Source() *Store { return p.store }
