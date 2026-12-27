package wfcodemode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in code-mode plugin id.
const PluginID wfcore.PluginID = "tool.codemode"

// ToolName is the single tool the plugin registers.
const ToolName = "codemode"

const schema = `{
  "type":"object",
  "properties":{
    "code":{"type":"string","description":"JavaScript body. Call tools as tools.<name>({...}); use text(value) to append output; return a value to hand it back."}
  },
  "required":["code"],
  "additionalProperties":false
}`

type plugin struct {
	cfg config
}

type config struct {
	TimeoutMS      int `toml:"timeout_ms"`
	MaxOutputBytes int `toml:"max_output_bytes"`
}

func (c config) withDefaults() config {
	if c.TimeoutMS <= 0 {
		c.TimeoutMS = 60_000
	}
	if c.MaxOutputBytes <= 0 {
		c.MaxOutputBytes = 24 << 10
	}
	return c
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&plugin{}).Meta() },
		New:  func() wfcore.Plugin { return &plugin{} },
	})
}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Requires: []wfcore.PluginID{"tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *plugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3002, Op: "codemode_registry_missing",
			Msg: string(PluginID) + " requires tool.registry"}
	}
	p.cfg = loadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	return reg.Register(ToolName, &Tool{
		Registry: func() wfcore.ToolRegistry {
			r, _ := wfcore.Get[wfcore.ToolRegistry](cx)
			return r
		},
		Timeout:        time.Duration(p.cfg.TimeoutMS) * time.Millisecond,
		MaxOutputBytes: p.cfg.MaxOutputBytes,
	})
}

func (p *plugin) Shutdown() {}

// Tool is the model-facing codemode tool. Registry is a function because a
// tool may register after this plugin initialises.
type Tool struct {
	Registry       func() wfcore.ToolRegistry
	Timeout        time.Duration
	MaxOutputBytes int
}

func (t *Tool) Schema() json.RawMessage { return json.RawMessage(schema) }
func (t *Tool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	// A script can call any tool, including writers, so it never joins a
	// parallel batch.
	return wfcore.ParallelUnsafe
}
func (t *Tool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (t *Tool) IsReadOnly() bool                          { return false }
func (t *Tool) RequiresUserInteraction() bool             { return false }

func (t *Tool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return errResult("WF3001: " + err.Error()), nil
	}
	if strings.TrimSpace(req.Code) == "" {
		return errResult("WF3001: code is required"), nil
	}
	var registry wfcore.ToolRegistry
	if t.Registry != nil {
		registry = t.Registry()
	}
	res := Run(ctx, Options{
		Registry:       registry,
		Timeout:        t.Timeout,
		MaxOutputBytes: t.MaxOutputBytes,
	}, req.Code)
	var b strings.Builder
	for _, line := range res.Output {
		b.WriteString(line)
		if !strings.HasSuffix(line, "\n") {
			b.WriteByte('\n')
		}
	}
	if res.Value != nil {
		v, err := json.Marshal(res.Value)
		if err != nil {
			v = []byte(fmt.Sprint(res.Value))
		}
		b.WriteString("=> ")
		b.Write(v)
		b.WriteByte('\n')
	}
	if res.Err != nil {
		r := errResult(res.Err.Error())
		r.Content += b.String()
		return r, nil
	}
	content := b.String()
	if strings.TrimSpace(content) == "" {
		content = "(script produced no output)"
	}
	return &wfcore.ToolResult{Content: content}, nil
}

func errResult(msg string) *wfcore.ToolResult {
	return &wfcore.ToolResult{IsError: true, Content: msg}
}

// loadConfig reads [plugins.options."tool.codemode"]. A missing or partial file
// is not an error: the defaults are the contract.
func loadConfig(path string) config {
	var cfg config
	if path == "" {
		return cfg.withDefaults()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg.withDefaults()
	}
	var raw struct {
		Plugins struct {
			Options map[string]map[string]any `toml:"options"`
		} `toml:"plugins"`
	}
	if err := toml.Unmarshal(b, &raw); err != nil {
		return cfg.withDefaults()
	}
	var doc map[string]any
	if err := toml.Unmarshal(b, &doc); err != nil {
		return cfg.withDefaults()
	}
	sec, ok := wfconfig.PluginOptionsFromTable(doc, string(PluginID))
	if !ok {
		return cfg.withDefaults()
	}
	if n, ok := sec["timeout_ms"].(int64); ok {
		cfg.TimeoutMS = int(n)
	}
	if n, ok := sec["max_output_bytes"].(int64); ok {
		cfg.MaxOutputBytes = int(n)
	}
	return cfg.withDefaults()
}

func (t *Tool) Description() string {
	return "Run a JavaScript snippet that calls other tools; only the printed result enters context. Input: code."
}
