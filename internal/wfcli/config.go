package wfcli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func runConfig(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "wf config: expected dump|validate")
		return 2
	}
	cmd := args[0]
	path, jsonOut := parseConfigArgs(args[1:])
	if path == "" {
		path = os.Getenv("WF_CONFIG")
	}
	if path == "" {
		fmt.Fprintln(stderr, "wf config: --config FILE or WF_CONFIG is required")
		return 2
	}
	switch cmd {
	case "dump":
		cfg, err := wfprovider.LoadProviderConfig(path)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		dump := cfg.DumpRedacted()
		if jsonOut {
			b, _ := json.MarshalIndent(dump, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return 0
		}
		fmt.Fprintf(stdout, "default_wire: %s\n", dump.DefaultWire)
		for name, p := range dump.Providers {
			fmt.Fprintf(stdout, "provider %s: kind=%s wire=%s model=%s credential=%s env=%s\n",
				name, p.Kind, p.Wire, p.Model, p.Credential, p.APIKeyEnv)
		}
		return 0
	case "validate":
		if _, err := wfprovider.LoadProviderConfig(path); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, "ok")
		return 0
	default:
		fmt.Fprintf(stderr, "wf config: unknown subcommand %q\n", cmd)
		return 2
	}
}

func parseConfigArgs(args []string) (path string, jsonOut bool) {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			jsonOut = true
		case args[i] == "--config" && i+1 < len(args):
			path = args[i+1]
			i++
		case len(args[i]) > 0 && args[i][0] != '-' && path == "":
			path = args[i]
		}
	}
	return
}

type pluginConfigFile struct {
	Plugins struct {
		Preset  string   `toml:"preset"`
		Enable  []string `toml:"enable"`
		Disable []string `toml:"disable"`
	} `toml:"plugins"`
}

// LoadEnabledPlugins reads the [plugins] section used by graph/diff/check.
func LoadEnabledPlugins(path string) (*wfcore.EnabledPlugins, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cf pluginConfigFile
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
