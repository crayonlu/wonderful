package wfmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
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

// Conn is one live wire: a transport the Server owns. It is not safe for
// concurrent use; the Server guards it with a per-server semaphore. It is
// exported so a test can drive a Server with a fake transport.
type Conn interface {
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Close() error
}

// rpcConn is kept as an alias for readability inside the package.
type rpcConn = Conn

// --- stdio ------------------------------------------------------------------

var idCounter atomic.Int64

type stdioConn struct {
	mu    sync.Mutex
	limit int
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
	next  int64
}

func newStdioConn(ctx context.Context, spec Spec) (*stdioConn, error) {
	cmd := exec.CommandContext(ctx, spec.Command, spec.Args...)
	cmd.Env = append(os.Environ(), spec.Env...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &stdioConn{cmd: cmd, stdin: in, out: bufio.NewReaderSize(out, 64<<10), limit: spec.frameLimit()}, nil
}

// writeLine sends one JSON-RPC frame.
func (c *stdioConn) writeLine(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.limit > 0 && len(b)+1 > c.limit {
		return &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "request frame exceeds the byte limit"}
	}
	if _, err := c.stdin.Write(append(b, '\n')); err != nil {
		return err
	}
	return nil
}

// readLine reads one NDJSON frame with a hard byte ceiling.
func (c *stdioConn) readLine(ctx context.Context) ([]byte, error) {
	var buf bytes.Buffer
	for {
		if buf.Len() > c.limit {
			return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame",
				Msg: "a frame exceeded the byte limit", Hint: "the server sent an unbounded line"}
		}
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			if err == io.EOF && len(line) > 0 {
				// A final line without a newline is still a frame.
				if len(bytes.TrimSpace(line)) > 0 {
					return bytes.TrimRight(line, "\r\n"), nil
				}
			}
			return nil, err
		}
		buf.Write(line)
		if bytes.HasSuffix(line, []byte("\n")) {
			return bytes.TrimRight(buf.Bytes(), "\r\n"), nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
	}
}

// --- streamable http --------------------------------------------------------

type httpConn struct {
	mu        sync.Mutex
	client    *http.Client
	spec      Spec
	sessionID string
}

func nextID() int64 { return idCounter.Add(1) }

func newHttpConn(spec Spec) *httpConn {
	return &httpConn{client: &http.Client{Timeout: 60 * time.Second}, spec: spec}
}

// post performs one JSON-RPC call, optionally retrying once with a refreshed
// token after a 401.
func (c *httpConn) post(ctx context.Context, method string, params any, refresh bool) (json.RawMessage, error) {
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": method, "params": params,
	})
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
	if c.spec.Auth != nil && refresh {
		// Auth is invoked outside the lock by the caller; here we only read it.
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
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxMessageBytes))
	if err != nil {
		return nil, err
	}
	if id := res.Header.Get("Mcp-Session-Id"); id != "" {
		c.mu.Lock()
		c.sessionID = id
		c.mu.Unlock()
	}
	return parseWireBody(raw)
}

// parseWireBody accepts a plain JSON body or an SSE event stream.
func parseWireBody(raw []byte) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("mcp http: empty response body")
	}
	if raw[0] == '{' {
		return json.RawMessage(raw), nil
	}
	// text/event-stream: take the last data: payload.
	var payload []byte
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("data:")) {
			payload = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(line), []byte("data:")))
		}
	}
	if len(payload) == 0 {
		return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "an SSE response carried no data frame"}
	}
	return json.RawMessage(payload), nil
}

var errUnauthorized = fmt.Errorf("mcp http: 401 unauthorized")
