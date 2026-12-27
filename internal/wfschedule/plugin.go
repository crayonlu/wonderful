package wfschedule

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in scheduler plugin id.
const PluginID wfcore.PluginID = "schedule.cron"

type plugin struct{ s *Scheduler }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&plugin{}).Meta() },
		New:  func() wfcore.Plugin { return &plugin{} },
	})
}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindScheduler,
		ABI: wfcore.PluginABI,
	}
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Schedule struct {
				Cron struct {
					StatePath          string `toml:"state_path"`
					DefaultTTLDays     int    `toml:"default_ttl_days"`
					GoalMaxRounds      uint32 `toml:"goal_default_max_rounds"`
					BlockedAfterRounds int    `toml:"blocked_after_rounds"`
				} `toml:"cron"`
			} `toml:"schedule"`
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
			c := cfg.Plugins.Options.Schedule.Cron
			opts.StatePath = c.StatePath
			opts.DefaultTTLDays = c.DefaultTTLDays
			opts.GoalMaxRounds = c.GoalMaxRounds
			opts.BlockedAfterRounds = c.BlockedAfterRounds
		}
	}
	if opts.StatePath == "" {
		if v := os.Getenv("WF_SCHEDULE_PATH"); v != "" {
			opts.StatePath = v
		} else if home, err := os.UserHomeDir(); err == nil {
			opts.StatePath = filepath.Join(home, ".wonderful", "schedule.json")
		}
	}
	s, err := New(opts)
	if err != nil {
		return err
	}
	p.s = s
	wfcore.Provide[*Scheduler](cx, s)
	return nil
}

func (p *plugin) Shutdown() {}
