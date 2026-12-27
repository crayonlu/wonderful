package wfmcp

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in MCP client plugin.
const PluginID wfcore.PluginID = "mcp.client"

type mcpPlugin struct{}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&mcpPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &mcpPlugin{} },
	})
}

func (p *mcpPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindMcpClient,
		Features: wfcore.CapNetEgress, ABI: wfcore.PluginABI,
		Permissions: wfcore.Permissions{NetHosts: []string{"*"}, Exec: true},
		// The registrar must exist before Init injects server tools; without the
		// edge this plugin can initialise first and fail with WF6600.
		Requires: []wfcore.PluginID{"tool.registry"},
	}
}

// Init connects every configured server and injects its tools. A server that
// cannot be reached is reported and skipped: one broken server must not stop the
// run, but the reason is observable rather than silent.
func (p *mcpPlugin) Init(cx *wfcore.PluginCtx) error {
	settings, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	// OAuth (0604) needs a credential store; the hooks make an interactive
	// authorization possible from a terminal and fail closed elsewhere.
	if store, ok := wfcore.Get[wfcore.CredentialStore](cx); ok {
		settings.Store = store
	}
	settings.OAuth = DefaultOAuthHooks()
	// External plugins (configured MCP servers) declare net + exec reach, so
	// they must be trusted before we spawn or dial anything (issue 1101 D2).
	trustMode, trustedIDs := wfconfig.PluginTrust(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	externalIDs := make([]string, 0, len(settings.Servers))
	for _, s := range settings.Servers {
		externalIDs = append(externalIDs, PluginIDForServer(s.Name))
	}
	untrustedIDs, terr := CheckTrust(trustMode, trustedIDs, externalIDs)
	if terr != nil {
		return terr
	}
	publish := func(ev wfcore.CapabilityEvent) {
		if bus, ok := wfcore.Get[*wfcore.EventBus](cx); ok {
			bus.PublishCapability(ev)
		}
	}
	for _, id := range untrustedIDs {
		publish(wfcore.PluginUntrusted{
			Plugin:      id,
			Permissions: []string{"net", "exec"},
			HowToTrust:  "[plugins] trusted = [\"" + id + "\"]",
		})
	}
	pool, perr := NewPool(settings, publish)
	if perr != nil {
		return perr
	}
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_registry_missing",
			Msg: string(PluginID) + " requires tool.registry"}
	}
	src, sourced := reg.(wfcore.ToolSourceRegistrar)
	for _, tool := range pool.Tools() {
		spec := tool
		mt := mcpTool{id: spec.ID, def: spec, pool: pool}
		var err error
		if sourced {
			// Provenance lets the registry fold large MCP catalogs behind
			// search_tools instead of putting every schema on the wire.
			err = src.RegisterFrom("mcp:"+spec.Server, tool.Name, mt)
		} else {
			err = reg.Register(tool.Name, mt)
		}
		if err != nil {
			return err
		}
	}
	wfcore.Provide[*Pool](cx, pool)
	return nil
}

func (p *mcpPlugin) Shutdown() {}

// mcpTool is one injected MCP server tool. Results flow through the registry
// choke point, so redaction and 24 KB shaping apply to them like any tool.
type mcpTool struct {
	id   wfcore.McpToolID
	def  wfcore.McpTool
	pool *Pool
}

func (t mcpTool) Schema() json.RawMessage {
	if len(t.def.InputSchema) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return t.def.InputSchema
}

// ParallelSafety: a read-only remote tool can run concurrently, but two
// unannotated calls against the same server may mutate shared state, so they
// are serialized. Before annotations were parsed every call claimed to be safe.
func (t mcpTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	if t.def.ReadOnly {
		return wfcore.ParallelSafe
	}
	return wfcore.ParallelUnsafe
}
func (t mcpTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (t mcpTool) IsReadOnly() bool                          { return t.def.ReadOnly }
func (t mcpTool) RequiresUserInteraction() bool             { return false }

// Description is the server's own one-line summary; search_tools ranks on it.
func (t mcpTool) Description() string { return t.def.Description }

func (t mcpTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	res, err := t.pool.Call(ctx, t.id, args)
	if err != nil {
		return nil, err
	}
	return &wfcore.ToolResult{ID: "", Name: t.def.Name, Content: res.Content, IsError: res.IsError}, nil
}

// Pool is the set of connected servers and their injected tools.
type Pool struct {
	servers []*Server
	tools   map[wfcore.McpToolID]wfcore.McpTool
	owner   map[wfcore.McpToolID]string
}

// NewPool connects every server in the configuration.
func NewPool(cfg PoolConfig, observer func(wfcore.CapabilityEvent)) (*Pool, error) {
	base := cfg.Settings.toConfig()
	names := make([]string, 0, len(cfg.Servers))
	for _, s := range cfg.Servers {
		names = append(names, s.Name)
	}
	if err := ValidateServerNames(names); err != nil {
		return nil, err
	}
	p := &Pool{tools: map[wfcore.McpToolID]wfcore.McpTool{}, owner: map[wfcore.McpToolID]string{}}
	for _, spec := range cfg.Servers {
		transport, err := spec.SpecWithStore(cfg.Store, cfg.OAuth)
		if err != nil {
			if observer != nil {
				observer(wfcore.McpServerFailed{Server: spec.Name, Reason: err.Error()})
			}
			continue
		}
		server, err := NewServer(transport, base)
		if err != nil {
			if observer != nil {
				observer(wfcore.McpServerFailed{Server: spec.Name, Reason: err.Error()})
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		h, cerr := server.Connect(ctx)
		cancel()
		if cerr != nil {
			_ = server.Close()
			if observer != nil {
				observer(wfcore.McpServerFailed{Server: spec.Name, Reason: cerr.Error()})
			}
			continue
		}
		tools, lerr := server.ListTools(context.Background())
		if lerr != nil {
			_ = server.Close()
			if observer != nil {
				observer(wfcore.McpServerFailed{Server: spec.Name, Reason: lerr.Error()})
			}
			continue
		}
		for _, tool := range tools {
			if _, taken := p.tools[tool.ID]; taken {
				_ = server.Close()
				return nil, &wfcore.WFError{Code: wfcore.WF6602, Op: "mcp_namespace",
					Msg:  "two servers produced the same tool id " + string(tool.ID),
					Hint: "rename one of the servers"}
			}
			p.tools[tool.ID] = tool
			p.owner[tool.ID] = server.Server()
		}
		p.servers = append(p.servers, server)
		if observer != nil {
			observer(wfcore.McpServerReady{Server: spec.Name, Protocol: h.ProtocolVersion, Tools: len(tools)})
		}
	}
	return p, nil
}

// connectTimeout bounds how long startup waits for one server.
const connectTimeout = 10_000_000_000 // 10s

// Tools returns every injected tool, sorted by name for a stable catalog.
func (p *Pool) Tools() []wfcore.McpTool {
	out := make([]wfcore.McpTool, 0, len(p.tools))
	for _, t := range p.tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Servers returns the connected servers for `wf mcp list`.
func (p *Pool) Servers() []*Server { return append([]*Server(nil), p.servers...) }

// Call routes a namespaced tool id to its owning server.
func (p *Pool) Call(ctx context.Context, id wfcore.McpToolID, args json.RawMessage) (*wfcore.McpResult, error) {
	server := p.owner[id]
	for _, s := range p.servers {
		if s.Server() == server {
			return s.Call(ctx, id, args)
		}
	}
	return nil, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_call", Msg: "no server owns tool " + string(id)}
}

// Close shuts every server down.
func (p *Pool) Close() error {
	var first error
	for _, s := range p.servers {
		if err := s.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}
