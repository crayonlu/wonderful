package wfsubagent

import (
	"context"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in in-process subagent runtime.
const PluginID wfcore.PluginID = "subagent.inproc"

type plugin struct{ rt *Runtime }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&plugin{}).Meta() },
		New:  func() wfcore.Plugin { return &plugin{} },
	})
}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindSubagentRuntime,
		Requires: []wfcore.PluginID{"tool.registry"}, ABI: wfcore.PluginABI,
	}
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Subagent struct {
				Inproc struct {
					GlobalMax    int `toml:"global_max"`
					PerParentMax int `toml:"per_parent_max"`
					MaxDepth     int `toml:"max_depth"`
				} `toml:"inproc"`
			} `toml:"subagent"`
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
	c := cfg.Plugins.Options.Subagent.Inproc
	p.rt = New(Options{GlobalMax: c.GlobalMax, PerParentMax: c.PerParentMax, MaxDepth: c.MaxDepth})
	// Expose the five spawn/wait/send/stop/list tools so a run can actually use
	// the runtime; the host binds a runner after instantiation (wfrun does).
	if reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx); ok {
		for name, tool := range NewTools(p.rt) {
			if err := reg.Register(name, tool); err != nil {
				return err
			}
		}
	}
	wfcore.Provide[*Runtime](cx, p.rt)
	wfcore.Provide[wfcore.SubagentRuntime](cx, coreAdapter{p.rt})
	return nil
}

func (p *plugin) Shutdown() {}

// coreAdapter exposes the runtime through the kernel's minimal contract.
type coreAdapter struct{ rt *Runtime }

func (a coreAdapter) Spawn(ctx context.Context, req wfcore.SpawnRequest) (wfcore.SubagentID, error) {
	id, err := a.rt.Spawn(ctx, SpawnReq{Prompt: req.Prompt})
	return wfcore.SubagentID(id), err
}
