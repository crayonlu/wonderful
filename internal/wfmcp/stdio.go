package wfmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// rpcReply is one correlated response delivered by the reader pump.
type rpcReply struct {
	result json.RawMessage
	err    error
}

// stdioConn speaks NDJSON JSON-RPC over a child process's stdin/stdout.
//
// A single reader-pump goroutine owns the stdout reader and routes responses
// by id to per-call buffered channels. Callers never read the pipe directly,
// so concurrent calls cannot steal each other's responses or race on the
// bufio.Reader, and a canceled context returns immediately without corrupting
// framing. Notifications are written without an id and never awaited.
type stdioConn struct {
	limit int
	cmd   *exec.Cmd
	stdin io.WriteCloser

	wmu sync.Mutex // serializes writes to stdin

	mu      sync.Mutex
	stderr  *stderrRing
	pending map[int64]chan rpcReply
	closed  bool
	err     error
	done    chan struct{}
	once    sync.Once
}

func newStdioConn(ctx context.Context, spec Spec) (*stdioConn, error) {
	cmd := exec.Command(spec.Command, spec.Args...)
	cmd.Env = append(cmd.Environ(), spec.Env...)
	setProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	// Keep stderr out of stdout's framing channel, but retain its tail so a
	// failure explains itself ("WF6604 ... stderr: ...") instead of discarding
	// the server's own diagnostics.
	ring := newStderrRing(4 << 10)
	cmd.Stderr = ring
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, err
	}
	c := &stdioConn{
		limit: spec.frameLimit(), cmd: cmd, stdin: in, stderr: ring,
		pending: make(map[int64]chan rpcReply), done: make(chan struct{}),
	}
	go c.pump(out)
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Close()
		case <-c.done:
		}
	}()
	return c, nil
}

// pump reads frames from stdout (the only reader) and routes by id.
func (c *stdioConn) pump(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := c.readFrame(br)
		if err != nil {
			c.fail(err)
			return
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var env struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(trimmed, &env); err != nil {
			c.fail(&wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "a stdio frame was not JSON"})
			return
		}
		if env.Method != "" || len(env.ID) == 0 {
			// Server notification or server-initiated request without matching id:
			// never mistake it for a response to a pending client call.
			continue
		}
		idStr := strings.TrimSpace(string(env.ID))
		idStr = strings.Trim(idStr, `"`)
		id, perr := strconv.ParseInt(idStr, 10, 64)
		if perr != nil {
			continue
		}
		rep := rpcReply{result: env.Result}
		if env.Error != nil {
			rep.err = &wfcore.WFError{Code: wfcore.WF6606, Op: "mcp_rpc",
				Msg: "mcp rpc error: " + env.Error.Message}
		}
		c.mu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		c.mu.Unlock()
		if ok {
			ch <- rep
		}
	}
}

func (c *stdioConn) readFrame(br *bufio.Reader) ([]byte, error) {
	var buf bytes.Buffer
	for {
		part, err := br.ReadSlice('\n')
		if buf.Len()+len(part) > c.limit {
			return nil, &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame",
				Msg: "a stdio frame exceeded the byte limit"}
		}
		buf.Write(part)
		if err == nil {
			return bytes.TrimRight(buf.Bytes(), "\r\n"), nil
		}
		if errors.Is(err, io.EOF) {
			if buf.Len() > 0 {
				return bytes.TrimRight(buf.Bytes(), "\r\n"), nil
			}
			return nil, io.EOF
		}
		// bufio.ErrBufferFull: keep accumulating within the byte limit.
	}
}

// fail records the terminal transport error and wakes every waiter.
func (c *stdioConn) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	if tail := c.stderrTail(); tail != "" && err != nil {
		err = fmt.Errorf("%w (stderr: %s)", err, tail)
	}
	c.err = err
	close(c.done)
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

// writeFrame marshals and writes one newline-delimited frame under wmu.
func (c *stdioConn) writeFrame(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if c.limit > 0 && len(b)+1 > c.limit {
		return &wfcore.WFError{Code: wfcore.WF6603, Op: "mcp_frame", Msg: "request frame exceeds the byte limit"}
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := writeAll(c.stdin, append(b, '\n')); err != nil {
		return err
	}
	return nil
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// Call sends one JSON-RPC request and waits for the matching response id.
func (c *stdioConn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := nextID()
	ch := make(chan rpcReply, 1)
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.writeFrame(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case rep, ok := <-ch:
		if !ok {
			c.mu.Lock()
			err := c.err
			c.mu.Unlock()
			if err != nil {
				return nil, err
			}
			return nil, io.EOF
		}
		return rep.result, rep.err
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.done:
		c.mu.Lock()
		err := c.err
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
}

// Notify sends a JSON-RPC notification (no id) and never waits for a reply.
func (c *stdioConn) Notify(ctx context.Context, method string, params any) error {
	_ = ctx
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	return c.writeFrame(msg)
}

// Close closes pipes, kills the process group and reaps the child once.
func (c *stdioConn) Close() error {
	c.fail(io.EOF)
	c.once.Do(func() {
		_ = c.stdin.Close()
		killProcessGroup(c.cmd)
		waitDone := make(chan struct{})
		go func() {
			_ = c.cmd.Wait()
			close(waitDone)
		}()
		select {
		case <-waitDone:
		case <-time.After(3 * time.Second):
		}
	})
	return nil
}

// stderrRing keeps the tail of a child's stderr under a mutex.
type stderrRing struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func newStderrRing(limit int) *stderrRing { return &stderrRing{limit: limit} }

func (r *stderrRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.limit {
		r.buf = append(r.buf[:0], r.buf[len(r.buf)-r.limit:]...)
	}
	return len(p), nil
}

func (r *stderrRing) Tail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.TrimSpace(string(r.buf))
}

// stderrTail is safe when the ring is absent (legacy constructions).
func (c *stdioConn) stderrTail() string {
	if c.stderr == nil {
		return ""
	}
	return c.stderr.Tail()
}
