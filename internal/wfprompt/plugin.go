package wfprompt

import (
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in prompt assembler plugin id.
const PluginID wfcore.PluginID = "context.prompt"

type promptPlugin struct{ a *Assembler }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&promptPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &promptPlugin{} },
	})
}

func (p *promptPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindPromptAssembler,
		Features: wfcore.CapFSRead,
		ABI:      wfcore.PluginABI,
	}
}

func (p *promptPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	p.a = NewAssembler(cfg)
	wfcore.Provide[*Assembler](cx, p.a)
	return nil
}

func (p *promptPlugin) Shutdown() {}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Context struct {
				Prompt promptOptions `toml:"prompt"`
			} `toml:"context"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// promptOptions uses pointers for booleans so an omitted key keeps its default
// instead of decoding as TOML's zero value false.
type promptOptions struct {
	InstructionFiles   []string                 `toml:"instruction_files"`
	MaxImportDepth     int                      `toml:"max_import_depth"`
	IncludeToolSchemas *bool                    `toml:"include_tool_schemas"`
	IncludeMemory      *bool                    `toml:"include_memory"`
	BoundaryOrder      uint16                   `toml:"boundary_order"`
	Segments           map[string]SegmentConfig `toml:"segments"`
}

func (o promptOptions) apply(c Config) Config {
	c.InstructionFiles = o.InstructionFiles
	c.MaxImportDepth = o.MaxImportDepth
	c.BoundaryOrder = o.BoundaryOrder
	c.Segments = o.Segments
	if o.IncludeToolSchemas != nil {
		c.IncludeToolSchemas = *o.IncludeToolSchemas
	}
	if o.IncludeMemory != nil {
		c.IncludeMemory = *o.IncludeMemory
	}
	return c.withDefaults()
}

// LoadConfig reads [plugins.options.context.prompt].
func LoadConfig(path string) (Config, error) {
	if path == "" {
		return DefaultConfig(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return raw.Plugins.Options.Context.Prompt.apply(DefaultConfig()), nil
}
