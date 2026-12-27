package wfworkflow

import (
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in workflow engine plugin id.
const PluginID wfcore.PluginID = "workflow.dag"

type plugin struct{ e *Engine }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&plugin{}).Meta() },
		New:  func() wfcore.Plugin { return &plugin{} },
	})
}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindWorkflowEngine,
		Requires: []wfcore.PluginID{"subagent.inproc"},
		ABI:      wfcore.PluginABI,
	}
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Workflow struct {
				Dag struct {
					MaxLayerWidth int    `toml:"max_layer_width"`
					StateDir      string `toml:"state_dir"`
				} `toml:"dag"`
			} `toml:"workflow"`
		} `toml:"options"`
	} `toml:"plugins"`
}

func (p *plugin) Init(cx *wfcore.PluginCtx) error {
	var cfg rawConfig
	if path := wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			if err := toml.Unmarshal(b, &cfg); err != nil {
				return err
			}
		}
	}
	p.e = New(Options{
		MaxLayerWidth: cfg.Plugins.Options.Workflow.Dag.MaxLayerWidth,
		StateDir:      cfg.Plugins.Options.Workflow.Dag.StateDir,
	})
	wfcore.Provide[*Engine](cx, p.e)
	return nil
}

func (p *plugin) Shutdown() {}
