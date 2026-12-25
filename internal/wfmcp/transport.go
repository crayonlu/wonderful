package wfmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// maxMessageBytes bounds one NDJSON frame so a chatty server cannot exhaust
// memory (pi's bounded line transport).
const maxMessageBytes = 16 << 20

// Kind selects a transport.
type Kind int

const (
	KindStdio Kind = iota
	KindHttp
)

// Spec is one server's transport configuration.
type Spec struct {
	Name    string
	Kind    Kind
	Command string
	Args    []string
	Env     []string
	URL     string
	// Auth is an optional bearer refresher: it is called once on 401.
	Auth func(ctx context.Context) (token string, err error)
	// Headers are static request headers (non-secret values).
	Headers map[string]string
	// HeaderEnv maps a header name to an environment variable holding its
	// value. The variable is read per request, so a rotated token is picked up
	// without rewriting config, and the value never lands in the config file.
	HeaderEnv map[string]string
	// MaxFrameBytes bounds one NDJSON frame. Zero uses the 16 MiB default.
	MaxFrameBytes int
}

func (s Spec) frameLimit() int {
	if s.MaxFrameBytes > 0 {
		return s.MaxFrameBytes
	}
	return maxMessageBytes
}

func (s Spec) Validate() error {
	if s.Name == "" {
		return &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config", Msg: "a server needs a name"}
	}
	switch s.Kind {
	case KindStdio:
		if s.Command == "" {
			return &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config", Msg: "server " + s.Name + " needs a command"}
		}
	case KindHttp:
		if s.URL == "" {
			return &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config", Msg: "server " + s.Name + " needs a url"}
		}
	default:
		return &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config", Msg: "server " + s.Name + " has an unknown transport"}
	}
	return nil
}

// Conn is one live wire: a transport the Server owns. It is exported so a
// test can drive a Server with a fake transport. Real transports additionally
// implement Notify.
type Conn interface {
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Close() error
}

// rpcConn is kept as an alias for readability inside the package.
type rpcConn = Conn

var idCounter atomic.Int64

func nextID() int64 { return idCounter.Add(1) }

// --- streamable http --------------------------------------------------------

type httpConn struct {
	mu        sync.Mutex
	client    *http.Client
	spec      Spec
	sessionID string
}

func newHttpConn(spec Spec) *httpConn {
	return &httpConn{client: &http.Client{Timeout: 60 * time.Second}, spec: spec}
}

// post performs one JSON-RPC request (or notification). Request ids are
// unique and matched against responses; notifications omit id and never
// expect a response body.
func (c *httpConn) post(ctx context.Context, method string, params any, refresh, notification bool) (json.RawMessage, error) {
	var body []byte
	var err error
	var id int64
	if notification {
		msg := map[string]any{"jsonrpc": "2.0", "method": method}
		if params != nil {
			msg["params"] = params
		}
		body, err = json.Marshal(msg)
	} else {
		id = nextID()
		body, err = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	}
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.spec.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range c.spec.Headers {
		req.Header.Set(k, v)
	}
	for k, env := range c.spec.HeaderEnv {
		v := os.Getenv(env)
		if v == "" {
			return nil, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config",
				Msg:  "header " + k + " needs environment variable " + env,
				Hint: "set " + env + " before using this server"}
		}
		req.Header.Set(k, v)
	}
	c.mu.Lock()
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	c.mu.Unlock()
	if c.spec.Auth != nil {
		token, err := c.spec.Auth(ctx)
		if err != nil {
			return nil, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	_ = refresh // refresh flag is driven by the caller retrying once on 401

	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, errUnauthorized
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp http: server returned %d", res.StatusCode)
	}
	if id := res.Header.Get("Mcp-Session-Id"); id != "" {
		c.mu.Lock()
		c.sessionID = id
		c.mu.Unlock()
	}
	if notification {
		// Consume and discard so keep-alive connections can be reused.
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxMessageBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxMessageBytes {
		return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "response frame exceeds the byte limit"}
	}
	return parseWireBodyForID(raw, id)
}

// parseWireBodyForID accepts a plain JSON body or an SSE event stream and
// returns the JSON-RPC response whose id matches, skipping notifications and
// other interleaved server messages.
func parseWireBodyForID(raw []byte, want int64) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "empty response body"}
	}
	candidates := collectCandidates(raw)
	for _, cand := range candidates {
		rid, ok := idOfEnvelope(cand)
		if !ok {
			continue
		}
		if rid != want {
			continue
		}
		if err := envelopeValid(cand); err != nil {
			return nil, err
		}
		return json.RawMessage(cand), nil
	}
	return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "no JSON-RPC response matched the request id"}
}

func collectCandidates(raw []byte) [][]byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		return [][]byte{trimmed}
	}
	var out [][]byte
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		p := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(p) > 0 && p[0] == '{' {
			out = append(out, p)
		}
	}
	return out
}

func idOfEnvelope(raw []byte) (int64, bool) {
	var env struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, false
	}
	return env.ID, true
}

func envelopeValid(raw []byte) error {
	var env struct {
		JSONRPC string          `json:"jsonrpc"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "response was not JSON"}
	}
	if env.JSONRPC != "2.0" {
		return &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "response lacks jsonrpc:2.0"}
	}
	if len(env.Result) > 0 && len(env.Error) > 0 {
		return &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "response carries both result and error"}
	}
	if len(env.Result) == 0 && len(env.Error) == 0 {
		return &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "response carries neither result nor error"}
	}
	return nil
}

// Notify sends a Streamable HTTP notification (no id); 200/202/204 accepted.
func (c *httpConn) Notify(ctx context.Context, method string, params any) error {
	_, err := c.post(ctx, method, params, false, true)
	return err
}

// Close closes idle HTTP connections.
func (c *httpConn) Close() error {
	c.client.CloseIdleConnections()
	return nil
}

var errUnauthorized = fmt.Errorf("mcp http: 401 unauthorized")
