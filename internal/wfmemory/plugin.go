package wfmemory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in memory plugin id.
const PluginID wfcore.PluginID = "memory.markdown-fts"

// ToolName is the model-facing tool.
const ToolName = "memory"

const memorySchema = `{
  "type":"object",
  "properties":{
    "action":{"type":"string","enum":["add","update","delete","none"],"description":"What to change. Model writes are proposals until a human accepts them."},
    "scope":{"type":"string","enum":["user","project","session"],"description":"Memory layer; defaults to the configured scope."},
    "target":{"type":"string","description":"Topic slug for update/delete."},
    "text":{"type":"string","description":"The fact to remember, self-contained."},
    "reason":{"type":"string","description":"Why this is worth remembering."}
  },
  "required":["action"],"additionalProperties":false
}`

// Tool is the model-facing `memory` tool. Every call lands in the inbox.
type Tool struct{ S *Store }

func (Tool) Schema() json.RawMessage { return json.RawMessage(memorySchema) }
func (Tool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (Tool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (Tool) IsReadOnly() bool                          { return false }
func (Tool) RequiresUserInteraction() bool             { return false }

func (t Tool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Action string `json:"action"`
		Scope  string `json:"scope"`
		Target string `json:"target"`
		Text   string `json:"text"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return &wfcore.ToolResult{Content: string(wfcore.WF3001) + ": " + err.Error(), IsError: true}, nil
	}
	scope := Scope(req.Scope)
	if scope == "" {
		scope = t.S.Config().ScopeDefault
	}
	id, err := t.S.Propose(ctx, Proposal{
		Scope: scope, Action: Action(req.Action), Target: req.Target, Text: req.Text, Reason: req.Reason,
	})
	if err != nil {
		return &wfcore.ToolResult{Content: fmt.Sprintf("%s: %v", wfcore.CodeOf(err), err), IsError: true}, nil
	}
	return &wfcore.ToolResult{Content: fmt.Sprintf(
		"proposal %s recorded in the %s inbox; it is not visible to you until a human accepts it", id, scope)}, nil
}

type memoryPlugin struct{ s *Store }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&memoryPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &memoryPlugin{} },
	})
}

func (p *memoryPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindMemoryStore,
		Features: wfcore.CapFSRead | wfcore.CapFSWrite,
		Requires: []wfcore.PluginID{"tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *memoryPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfigContext(cx.Context(), wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	s, err := Open(cfg)
	if err != nil {
		return err
	}
	// redact.default may initialise after this plugin; resolve it per write.
	s.SetRedactor(func(text string) string {
		if r, ok := wfcore.Get[wfcore.SecretRedactor](cx); ok && r != nil {
			return r.Redact(text)
		}
		return text
	})
	p.s = s
	if reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx); ok {
		if err := reg.Register(ToolName, Tool{S: s}); err != nil {
			s.Close()
			return err
		}
	}
	wfcore.Provide[*Store](cx, s)
	return nil
}

func (p *memoryPlugin) Shutdown() {
	if p.s != nil {
		_ = p.s.Close()
	}
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Memory Config `toml:"memory"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// ScopeMemoryRoot optionally pins a session's memory root directory (0806).
const ScopeMemoryRoot wfcore.ScopeKey = "memory_root"

// LoadConfigContext applies Scope overrides for memory root and session id.
func LoadConfigContext(ctx context.Context, path string) (Config, error) {
	cfg, err := LoadConfig(path)
	if err != nil {
		return cfg, err
	}
	if root := wfcore.ScopeString(ctx, ScopeMemoryRoot, "WF_MEMORY_ROOT"); root != "" {
		cfg.Root = root
		if cfg.ProjectDir == "" || cfg.ProjectDir == filepath.Join(path, "project") {
			cfg.ProjectDir = filepath.Join(root, "project")
		}
	}
	if sid := wfcore.ScopeString(ctx, wfcore.ScopeSessionID, "WF_SESSION_ID"); sid != "" {
		cfg.SessionID = sid
	}
	return cfg.withDefaults(), nil
}

// LoadConfig reads [plugins.options.memory] and applies env overrides.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %s: %w", path, err)
		}
		var raw rawConfig
		if err := toml.Unmarshal(b, &raw); err != nil {
			return cfg, fmt.Errorf("parse config %s: %w", path, err)
		}
		cfg = raw.Plugins.Options.Memory
	}
	if v := os.Getenv("WF_MEMORY_ROOT"); v != "" {
		cfg.Root = v
	}
	if v := os.Getenv("WF_MEMORY_PROJECT_DIR"); v != "" {
		cfg.ProjectDir = v
	}
	if v := os.Getenv("WF_SESSION_ID"); v != "" {
		cfg.SessionID = v
	}
	return cfg.withDefaults(), nil
}

func (Tool) Description() string { return "Read, propose or manage workspace memory." }
