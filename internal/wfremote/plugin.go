package wfremote

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in remote-execution plugin id.
const PluginID wfcore.PluginID = "env.ssh"

// ToolName is the single tool the plugin registers.
const ToolName = "remote_shell"

const schema = `{
  "type":"object",
  "properties":{
    "command":{"type":"string","description":"Shell command line to run on the remote host."},
    "cwd":{"type":"string","description":"Remote working directory (optional)."}
  },
  "required":["command"],
  "additionalProperties":false
}`

type config struct {
	Target      string   `toml:"target"`
	Port        int      `toml:"port"`
	Identity    string   `toml:"identity_file"`
	ConnectSecs int      `toml:"connect_timeout_s"`
	Wrapper     []string `toml:"remote_wrapper"`
	MaxBytes    int      `toml:"max_output_bytes"`
	TimeoutSecs int      `toml:"timeout_s"`
}

type plugin struct{ tool *Tool }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&plugin{}).Meta() },
		New:  func() wfcore.Plugin { return &plugin{} },
	})
}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		// It spawns a local ssh client.
		Features:    wfcore.CapProcSpawn,
		Permissions: wfcore.Permissions{NetHosts: []string{"*"}, Exec: true},
		Requires:    []wfcore.PluginID{"tool.registry"},
		ABI:         wfcore.PluginABI,
	}
}

func (p *plugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3002, Op: "remote_registry_missing",
			Msg: string(PluginID) + " requires tool.registry"}
	}
	cfg := loadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	p.tool = &Tool{Exec: SSH{
		Target: cfg.Target, Port: cfg.Port, Identity: cfg.Identity,
		ConnectSecs: cfg.ConnectSecs, Wrapper: cfg.Wrapper, MaxBytes: cfg.MaxBytes,
	}}
	if cfg.TimeoutSecs > 0 {
		p.tool.Timeout = time.Duration(cfg.TimeoutSecs) * time.Second
	}
	return reg.Register(ToolName, p.tool)
}

func (p *plugin) Shutdown() {}

// Tool is the model-facing remote_shell tool.
type Tool struct {
	Exec    Executor
	Timeout time.Duration
}

func (*Tool) Schema() json.RawMessage { return json.RawMessage(schema) }
func (*Tool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	// A remote command can do anything, so it never joins a parallel batch.
	return wfcore.ParallelUnsafe
}
func (*Tool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapProcSpawn }
func (*Tool) IsReadOnly() bool                          { return false }
func (*Tool) RequiresUserInteraction() bool             { return false }

func (t *Tool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Command string `json:"command"`
		Cwd     string `json:"cwd"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return errResult("WF3001: " + err.Error()), nil
	}
	if strings.TrimSpace(req.Command) == "" {
		return errResult("WF3001: command is required"), nil
	}
	command := req.Command
	if req.Cwd != "" {
		command = "cd " + shellQuote(req.Cwd) + " && " + command
	}
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = Timeout
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := t.Exec.Run(rctx, command)
	if err != nil {
		if rctx.Err() != nil {
			return errResult("WF3102: remote command timed out"), nil
		}
		return errResult("WF3102: " + err.Error()), nil
	}
	var b strings.Builder
	b.WriteString(res.Stdout)
	if res.Stderr != "" {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(res.Stderr)
	}
	content := b.String()
	if content == "" {
		content = "(no output)"
	}
	if res.Exit != 0 {
		return &wfcore.ToolResult{IsError: true,
			Content: "WF3301: remote exit " + strconv.Itoa(res.Exit) + "\n" + content}, nil
	}
	return &wfcore.ToolResult{Content: content}, nil
}

func errResult(msg string) *wfcore.ToolResult {
	return &wfcore.ToolResult{IsError: true, Content: msg}
}

// loadConfig reads [plugins.options."env.ssh"]. A missing file is empty config,
// which surfaces as "target host is required" on the first call rather than at
// plugin init, so the plugin can be enabled harmlessly.
func loadConfig(path string) config {
	var cfg config
	if path == "" {
		return cfg
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	var raw struct {
		Plugins struct {
			Options map[string]map[string]any `toml:"options"`
		} `toml:"plugins"`
	}
	if err := toml.Unmarshal(b, &raw); err != nil {
		return cfg
	}
	sec, ok := raw.Plugins.Options[string(PluginID)]
	if !ok {
		return cfg
	}
	if v, ok := sec["target"].(string); ok {
		cfg.Target = v
	}
	if v, ok := sec["identity_file"].(string); ok {
		cfg.Identity = v
	}
	if v, ok := sec["port"].(int64); ok {
		cfg.Port = int(v)
	}
	if v, ok := sec["connect_timeout_s"].(int64); ok {
		cfg.ConnectSecs = int(v)
	}
	if v, ok := sec["max_output_bytes"].(int64); ok {
		cfg.MaxBytes = int(v)
	}
	if v, ok := sec["timeout_s"].(int64); ok {
		cfg.TimeoutSecs = int(v)
	}
	if list, ok := sec["remote_wrapper"].([]any); ok {
		for _, e := range list {
			if s, ok := e.(string); ok {
				cfg.Wrapper = append(cfg.Wrapper, s)
			}
		}
	}
	return cfg
}

func (*Tool) Description() string {
	return "Run a command on the configured remote host over ssh. Input: command, optional timeout_s."
}
