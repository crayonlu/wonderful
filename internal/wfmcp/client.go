package wfmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config tunes one server's behaviour. Defaults follow the issue.
type Config struct {
	ReconnectInitial time.Duration
	ReconnectMax     time.Duration
	ReconnectRetries int
	StdioConcurrency int
	HTTPConcurrency  int
	DescriptionMax   int
	OutputShaping    int
}

// DefaultConfig returns the documented defaults.
func DefaultConfig() Config {
	return Config{
		ReconnectInitial: time.Second,
		ReconnectMax:     30 * time.Second,
		ReconnectRetries: 5,
		StdioConcurrency: 3,
		HTTPConcurrency:  20,
		DescriptionMax:   2048,
		OutputShaping:    24 << 10,
	}
}

// Server is one connected MCP server: one transport, one namespace, one
// concurrency budget.
type Server struct {
	spec Spec
	cfg  Config

	sem    chan struct{}
	dialMu sync.Mutex
	mu     sync.Mutex
	conn   rpcConn
	ready  bool
	hand   *wfcore.McpHandshake
	tools  map[wfcore.McpToolID]wfcore.McpTool
	// dialer overrides dial() when a test injects a transport.
	dialer func(ctx context.Context) (rpcConn, error)
	// life bounds the child process, not the individual calls: a canceled
	// connect context must not kill a server we keep using.
	life     context.Context
	lifeStop context.CancelFunc
}

// NewTool adapts one pooled tool for a tool registry.
func NewTool(p *Pool, def wfcore.McpTool) wfcore.Tool {
	return mcpTool{id: def.ID, def: def, pool: p}
}

// NewServerWithConn injects a transport instead of dialing. Tests use it to
// drive a Server without spawning a process.
func NewServerWithConn(spec Spec, cfg Config, conn Conn) *Server {
	cfg = cfg.withDefaults()
	limit := cfg.StdioConcurrency
	if spec.Kind == KindHttp {
		limit = cfg.HTTPConcurrency
	}
	if limit < 1 {
		limit = 1
	}
	srv := &Server{spec: spec, cfg: cfg, sem: make(chan struct{}, limit)}
	srv.life, srv.lifeStop = context.WithCancel(context.Background())
	srv.dialer = func(context.Context) (rpcConn, error) { return conn, nil }
	return srv
}

// NewServer validates the spec and allocates its concurrency budget.
func NewServer(spec Spec, cfg Config) (*Server, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	limit := cfg.StdioConcurrency
	if spec.Kind == KindHttp {
		limit = cfg.HTTPConcurrency
	}
	if limit < 1 {
		limit = 1
	}
	srv := &Server{spec: spec, cfg: cfg, sem: make(chan struct{}, limit)}
	srv.life, srv.lifeStop = context.WithCancel(context.Background())
	return srv, nil
}

func (c Config) withDefaults() Config {
	if c.ReconnectInitial <= 0 {
		c.ReconnectInitial = time.Second
	}
	if c.ReconnectMax <= 0 {
		c.ReconnectMax = 30 * time.Second
	}
	if c.ReconnectRetries < 0 {
		c.ReconnectRetries = 0
	}
	if c.StdioConcurrency <= 0 {
		c.StdioConcurrency = 3
	}
	if c.HTTPConcurrency <= 0 {
		c.HTTPConcurrency = 20
	}
	if c.DescriptionMax <= 0 {
		c.DescriptionMax = 2048
	}
	if c.OutputShaping <= 0 {
		c.OutputShaping = 24 << 10
	}
	return c
}

// Server returns the configured name.
func (s *Server) Server() string { return s.spec.Name }

// Handshake returns the last negotiated handshake, or nil.
func (s *Server) Handshake() *wfcore.McpHandshake {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hand
}

// Close releases the transport.
func (s *Server) Close() error {
	if s.lifeStop != nil {
		s.lifeStop()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ready = false
	if s.conn == nil {
		return nil
	}
	err := s.conn.Close()
	s.conn = nil
	return err
}

// Connect performs the initialize handshake. ListTools and Call are rejected
// until this succeeds.
func (s *Server) Connect(ctx context.Context) (*wfcore.McpHandshake, error) {
	if err := s.ensure(ctx, true); err != nil {
		return nil, err
	}
	return s.Handshake(), nil
}

// ensure dials if needed and handshakes if needed. The handshake is mandatory
// before any tools/list or call (WF6601).
func (s *Server) ensure(ctx context.Context, force bool) error {
	s.mu.Lock()
	if s.conn != nil && s.ready && !force {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	s.dialMu.Lock()
	defer s.dialMu.Unlock()
	s.mu.Lock()
	if s.conn != nil && s.ready && !force {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	conn, err := s.dial(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.conn = conn
	s.ready = false
	s.hand = nil
	s.mu.Unlock()
	return s.handshake(ctx)
}

func (s *Server) dial(ctx context.Context) (rpcConn, error) {
	if s.dialer != nil {
		return s.dialer(ctx)
	}
	switch s.spec.Kind {
	case KindStdio:
		life := s.life
		if life == nil {
			life = ctx
		}
		c, err := newStdioConn(life, s.spec)
		if err != nil {
			return nil, wrapConn(err)
		}
		return c, nil
	case KindHttp:
		return newHttpConn(s.spec), nil
	default:
		return nil, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_dial", Msg: "unknown transport"}
	}
}

func wrapConn(err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return &wfcore.WFError{Code: wfcore.WF6601, Op: "mcp_stdio", Msg: "the server exited while starting"}
	}
	return err
}

// handshake sends initialize, then the initialized notification.
func (s *Server) handshake(ctx context.Context) error {
	sem := s.acquire(ctx)
	if sem == nil {
		return &wfcore.WFError{Code: wfcore.WF6601, Op: "mcp_handshake", Msg: "concurrency budget closed"}
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		s.release(sem)
		return &wfcore.WFError{Code: wfcore.WF6601, Op: "mcp_handshake", Msg: "no transport"}
	}

	var initRes struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := callInto(ctx, conn, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "wonderful", "version": "0.0.0"},
	}, &initRes); err != nil {
		s.release(sem)
		if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) || wfcore.CodeOf(err) != "" {
			// A dead transport is reconnectable; a typed error keeps its code
			// (a framing violation is WF6603, not a negotiation failure).
			return err
		}
		return &wfcore.WFError{Code: wfcore.WF6601, Op: "mcp_handshake", Msg: err.Error()}
	}
	// The initialized notification has no id and no result.
	_, _ = conn.Call(ctx, "notifications/initialized", nil)
	s.mu.Lock()
	s.hand = &wfcore.McpHandshake{
		ProtocolVersion: initRes.ProtocolVersion,
		ServerName:      initRes.ServerInfo.Name,
		ServerVersion:   initRes.ServerInfo.Version,
		Capabilities:    initRes.Capabilities,
	}
	s.ready = true
	s.mu.Unlock()
	s.release(sem)
	return nil
}

// acquire blocks for one slot of this server's concurrency budget.
func (s *Server) acquire(ctx context.Context) (release func()) {
	select {
	case s.sem <- struct{}{}:
		return func() { <-s.sem }
	case <-ctx.Done():
		return nil
	}
}

func (s *Server) release(f func()) { f() }

// ListTools returns this server's tools, namespaced and description-capped.
func (s *Server) ListTools(ctx context.Context) ([]wfcore.McpTool, error) {
	raw, err := s.invoke(ctx, "tools/list", nil)
	if err != nil {
		return nil, err
	}
	tools, perr := parseTools(s.spec.Name, s.cfg, raw)
	if perr != nil {
		return nil, perr
	}
	s.mu.Lock()
	s.tools = make(map[wfcore.McpToolID]wfcore.McpTool, len(tools))
	for _, t := range tools {
		s.tools[t.ID] = t
	}
	s.mu.Unlock()
	return tools, nil
}

// Call invokes a namespaced tool id. The registry's redaction and 24 KB shaping
// choke point still apply to the result.
func (s *Server) Call(ctx context.Context, id wfcore.McpToolID, args json.RawMessage) (*wfcore.McpResult, error) {
	if _, err := DecodeID(string(id)); err != nil {
		return nil, err
	}
	s.mu.Lock()
	def, known := s.tools[id]
	s.mu.Unlock()
	if !known {
		return nil, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_call", Msg: "unknown tool " + string(id)}
	}
	original := def.OriginalName
	var input any
	if len(args) > 0 {
		if err := json.Unmarshal(args, &input); err != nil {
			return nil, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_call", Msg: "arguments are not JSON"}
		}
	}
	raw, err := s.invoke(ctx, "tools/call", map[string]any{
		"name": original, "arguments": input,
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("mcp call: malformed response")
	}
	var b strings.Builder
	for _, c := range out.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
			continue
		}
		raw2, _ := json.Marshal(c)
		b.Write(raw2)
		b.WriteByte('\n')
	}
	return &wfcore.McpResult{Content: b.String(), IsError: out.IsError}, nil
}

// invoke performs one RPC with the reconnect budget. It returns the result, so
// a successful retry always hands the caller real data.
func (s *Server) invoke(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var last error
	for attempt := 0; attempt <= s.cfg.ReconnectRetries; attempt++ {
		if attempt > 0 && !s.backoff(ctx, attempt-1) {
			break
		}
		if err := s.ensure(ctx, attempt > 0); err != nil {
			last = err
			if !reconnectable(err) {
				return nil, err
			}
			continue
		}
		release := s.acquire(ctx)
		if release == nil {
			return nil, ctx.Err()
		}
		s.mu.Lock()
		conn := s.conn
		s.mu.Unlock()
		if conn == nil {
			release()
			last = &wfcore.WFError{Code: wfcore.WF6601, Op: "mcp_call", Msg: "no transport"}
			continue
		}
		raw, err := conn.Call(ctx, method, params)
		release()
		if err == nil {
			return raw, nil
		}
		last = err
		if !reconnectable(err) {
			return nil, err
		}
		s.drop()
	}
	return nil, &wfcore.WFError{Code: wfcore.WF6604, Op: "mcp_reconnect",
		Msg: fmt.Sprintf("reconnect budget exhausted for %s: %v", s.spec.Name, last)}
}

func (s *Server) drop() {
	s.mu.Lock()
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	s.ready = false
	s.hand = nil
	s.mu.Unlock()
}

// backoff sleeps with jitter between two attempts; it reports false when the
// context ends or the cap is reached.
func (s *Server) backoff(ctx context.Context, attempt int) bool {
	d := s.cfg.ReconnectInitial
	for i := 0; i < attempt && d < s.cfg.ReconnectMax; i++ {
		d *= 2
		if d > s.cfg.ReconnectMax {
			d = s.cfg.ReconnectMax
		}
	}
	// Deterministic jitter derived from the attempt: no extra dependency, and it
	// still spreads simultaneous restarts.
	d += time.Duration((attempt*17)%1000) * time.Millisecond
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// reconnectable reports whether an error is worth another attempt.
func reconnectable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, errUnauthorized) {
		// httpConn already retried once with a refreshed token.
		return false
	}
	switch wfcore.CodeOf(err) {
	case wfcore.WF6603:
		// A framing violation is deterministic; another attempt repeats it.
		return false
	case wfcore.WF6601:
		// The server negotiated badly; a new process would do the same.
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "401") || strings.Contains(msg, "403") {
		return false
	}
	return true
}

func callInto(ctx context.Context, conn rpcConn, method string, params any, out any) error {
	raw, err := conn.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// parseTools turns a tools/list payload into namespaced McpTools.
func parseTools(server string, cfg Config, raw json.RawMessage) ([]wfcore.McpTool, error) {
	var out struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
			Annotations struct {
				ReadOnlyHint    bool `json:"readOnlyHint"`
				DestructiveHint bool `json:"destructiveHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF6601, Op: "mcp_tools_list", Msg: "malformed tools/list"}
	}
	tools := make([]wfcore.McpTool, 0, len(out.Tools))
	for _, t := range out.Tools {
		desc := t.Description
		if cfg.DescriptionMax > 0 && len(desc) > cfg.DescriptionMax {
			desc = desc[:cfg.DescriptionMax]
		}
		name := ToolName(server, t.Name)
		// readOnlyHint is advisory and only trusted when it is explicitly true
		// and the server does not also mark the tool destructive.
		readOnly := t.Annotations.ReadOnlyHint && !t.Annotations.DestructiveHint
		tools = append(tools, wfcore.McpTool{
			ID:           wfcore.McpToolID(EncodeID(name)),
			Name:         name,
			Server:       server,
			OriginalName: t.Name,
			Description:  desc,
			InputSchema:  t.InputSchema,
			ReadOnly:     readOnly,
		})
	}
	return tools, nil
}

// rpcConn methods ------------------------------------------------------------

func (c *stdioConn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := nextID()
	if err := c.writeLine(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	}); err != nil {
		return nil, err
	}
	for {
		line, err := c.readLine(ctx)
		if err != nil {
			return nil, err
		}
		var env struct {
			ID     *int64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &env); err != nil {
			return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "a frame was not JSON"}
		}
		if env.ID == nil || *env.ID != id {
			continue
		}
		if env.Error != nil {
			return nil, fmt.Errorf("mcp rpc %d: %s", env.Error.Code, env.Error.Message)
		}
		return env.Result, nil
	}
}

func (c *httpConn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := c.post(ctx, method, params, false)
	if errors.Is(err, errUnauthorized) {
		// Refresh the token once, then try a second time: no auth avalanche.
		raw, err = c.post(ctx, method, params, true)
	}
	if err != nil {
		return nil, err
	}
	return resultOf(raw)
}

// resultOf unwraps a JSON-RPC envelope, mirroring the stdio transport.
func resultOf(raw []byte) (json.RawMessage, error) {
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "response was not JSON"}
	}
	if env.Error != nil {
		return nil, fmt.Errorf("mcp rpc %d: %s", env.Error.Code, env.Error.Message)
	}
	return env.Result, nil
}

// Close releases the child process and its pipes.
func (c *stdioConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
	c.stdin, c.cmd = nil, nil
	return nil
}

// Close releases the HTTP session.
func (c *httpConn) Close() error { return nil }
