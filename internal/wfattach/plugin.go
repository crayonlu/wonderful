package wfattach

import (
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type attachPlugin struct{ a *Attacher }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&attachPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &attachPlugin{} },
	})
}

func (p *attachPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindAttachmentSource,
		Features: wfcore.CapFSRead,
		ABI:      wfcore.PluginABI,
	}
}

func (p *attachPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	p.a = New(cfg)
	wfcore.Provide[*Attacher](cx, p.a)
	return nil
}

func (p *attachPlugin) Shutdown() {}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Attach Config `toml:"attach"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// LoadConfig reads [plugins.options.attach].
func LoadConfig(path string) (Config, error) {
	if path == "" {
		return DefaultConfig(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return Config{}, err
	}
	return raw.Plugins.Options.Attach.withDefaults(), nil
}
