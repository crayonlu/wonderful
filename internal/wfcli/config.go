package wfcli

import (
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type configFile struct {
	Plugins struct {
		Preset  string   `toml:"preset"`
		Enable  []string `toml:"enable"`
		Disable []string `toml:"disable"`
	} `toml:"plugins"`
}

// LoadEnabledPlugins reads the [plugins] section of a config TOML file.
func LoadEnabledPlugins(path string) (*wfcore.EnabledPlugins, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cf configFile
	if err := toml.Unmarshal(data, &cf); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	ep := &wfcore.EnabledPlugins{Preset: cf.Plugins.Preset}
	for _, id := range cf.Plugins.Enable {
		ep.Enable = append(ep.Enable, wfcore.PluginID(id))
	}
	for _, id := range cf.Plugins.Disable {
		ep.Disable = append(ep.Disable, wfcore.PluginID(id))
	}
	return ep, nil
}
