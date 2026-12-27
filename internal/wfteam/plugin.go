package wfteam

import (
	"context"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// PluginID is the built-in team task board plugin id.
const PluginID wfcore.PluginID = "team.taskboard"

type plugin struct {
	b *Board
	d *Durable
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&plugin{}).Meta() },
		New:  func() wfcore.Plugin { return &plugin{} },
	})
}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTeamBoard,
		Requires: []wfcore.PluginID{"session.sqlite", "tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Team struct {
				Taskboard struct {
					MaxTasks int      `toml:"max_tasks"`
					Members  []string `toml:"members"`
				} `toml:"taskboard"`
			} `toml:"team"`
		} `toml:"options"`
	} `toml:"plugins"`
}

func (p *plugin) Init(cx *wfcore.PluginCtx) error {
	opts := Options{}
	if path := wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var cfg rawConfig
			if err := toml.Unmarshal(b, &cfg); err != nil {
				return err
			}
			opts.MaxTasks = cfg.Plugins.Options.Team.Taskboard.MaxTasks
			opts.Members = cfg.Plugins.Options.Team.Taskboard.Members
		}
	}
	if sess, ok := wfcore.Get[*wfdurable.Session](cx); ok {
		d, err := LoadDurable(context.Background(), sess, wfdurable.RootConversationID, opts)
		if err != nil {
			return err
		}
		p.d, p.b = d, d.b
	} else {
		p.b = New(opts)
	}
	wfcore.Provide[*Board](cx, p.b)
	if reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx); ok {
		return registerTools(reg, p.b, p.d)
	}
	return nil
}

func (p *plugin) Shutdown() {}
