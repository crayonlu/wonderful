// Package proto implements the wf.server.v1 framing and JSON-RPC 2.0 message
// discipline shared by the C/S server and its clients. It never imports the
// engine: protocol DTOs are pure data (ADR 0007 / 0008 / issue 0803).
package proto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sync"
)

const (
	WireSchema               = "wf.server.v1"
	ServerProtocolVer        = 1
	MaxFrameBytes     uint32 = 64 * 1024 * 1024
)

// Standard JSON-RPC 2.0 error codes; WFxxxx business codes live in Error.Data.Code.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	CodeServerBase     = -32000
)

var (
	ErrFrameTooLarge = errors.New("wf.server.v1: frame exceeds 64 MiB")
	ErrInvalidFrame  = errors.New("wf.server.v1: invalid JSON-RPC frame")
	extMethodRe      = regexp.MustCompile(`^_com\.wonderful/[a-z_/]+$`)
)

// FrameWriter writes one complete JSON value per frame.
type FrameWriter interface {
	WriteFrame(ctx context.Context, v any) error
}

// FrameReader reads one complete JSON value per frame. Partial frames survive
// context cancellation so the next call can continue without losing bytes.
type FrameReader interface {
	ReadFrame(ctx context.Context) (json.RawMessage, error)
}

// ErrorData carries the WFxxxx business error code inside error.data.
type ErrorData struct {
	Code string `json:"code"`
	Op   string `json:"op,omitempty"`
	Msg  string `json:"msg,omitempty"`
	Hint string `json:"hint,omitempty"`
}

// Error is the JSON-RPC error object with our typed business data.
type Error struct {
	Code    int       `json:"code"`
	Message string    `json:"message"`
	Data    ErrorData `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e.Data.Code != "" {
		return e.Data.Code + ": " + e.Message
	}
	return fmt.Sprintf("jsonrpc %d: %s", e.Code, e.Message)
}

// Message is the strictly validated JSON-RPC 2.0 message envelope.
type Message struct {
	ID         json.RawMessage `json:"id,omitempty"`
	Method     string          `json:"method,omitempty"`
	Params     json.RawMessage `json:"params,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      *Error          `json:"error,omitempty"`
	IsResponse bool            `json:"-"`
}

// IsNotification reports whether this message is a JSON-RPC notification.
func (m Message) IsNotification() bool {
	return m.Method != "" && len(m.ID) == 0
}

// ParseMessage validates the JSON-RPC 2.0 envelope without guessing:
// jsonrpc must be "2.0"; only standard root keys are allowed (custom data
// belongs in _meta inside params/result); id (if present) must be a non-empty
// string or integer; notifications carry no id; responses carry id.
func ParseMessage(raw json.RawMessage) (Message, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return Message{}, fmt.Errorf("%w: %v", ErrInvalidFrame, err)
	}
	v, ok := obj["jsonrpc"]
	if !ok {
		return Message{}, fmt.Errorf("%w: missing jsonrpc", ErrInvalidFrame)
	}
	var ver string
	if err := json.Unmarshal(v, &ver); err != nil || ver != "2.0" {
		return Message{}, fmt.Errorf("%w: jsonrpc must be 2.0", ErrInvalidFrame)
	}
	for k := range obj {
		switch k {
		case "jsonrpc", "id", "method", "params", "result", "error":
		default:
			return Message{}, fmt.Errorf("%w: unknown root key %q", ErrInvalidFrame, k)
		}
	}
	var m Message
	if id, ok := obj["id"]; ok {
		if !validID(id) {
			return Message{}, fmt.Errorf("%w: id must be string or integer", ErrInvalidFrame)
		}
		m.ID = append(json.RawMessage(nil), id...)
	}
	if method, ok := obj["method"]; ok {
		if err := json.Unmarshal(method, &m.Method); err != nil || m.Method == "" {
			return Message{}, fmt.Errorf("%w: invalid method", ErrInvalidFrame)
		}
		if !IsKnownMethod(m.Method) {
			return Message{}, fmt.Errorf("%w: method %q is not declared", ErrInvalidFrame, m.Method)
		}
	}
	if p, ok := obj["params"]; ok {
		var params map[string]json.RawMessage
		if err := json.Unmarshal(p, &params); err != nil {
			return Message{}, fmt.Errorf("%w: params must be an object", ErrInvalidFrame)
		}
		m.Params = append(json.RawMessage(nil), p...)
	}
	_, hasResult := obj["result"]
	_, hasError := obj["error"]
	if hasResult && hasError {
		return Message{}, fmt.Errorf("%w: result and error are mutually exclusive", ErrInvalidFrame)
	}
	if hasResult {
		m.IsResponse = true
		m.Result = append(json.RawMessage(nil), obj["result"]...)
	}
	if hasError {
		m.IsResponse = true
		var er Error
		if err := json.Unmarshal(obj["error"], &er); err != nil || er.Code == 0 || er.Message == "" {
			return Message{}, fmt.Errorf("%w: invalid error object", ErrInvalidFrame)
		}
		m.Error = &er
	}
	if len(m.ID) == 0 && m.IsResponse {
		return Message{}, fmt.Errorf("%w: response requires id", ErrInvalidFrame)
	}
	if m.Method != "" && m.IsResponse {
		return Message{}, fmt.Errorf("%w: message cannot be both request and response", ErrInvalidFrame)
	}
	return m, nil
}

func validID(raw json.RawMessage) bool {
	s := string(bytes.TrimSpace(raw))
	if s == "" || s == "null" {
		return false
	}
	if s[0] == '"' {
		var str string
		return json.Unmarshal(raw, &str) == nil && str != ""
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&n) != nil {
		return false
	}
	_, err := n.Int64()
	return err == nil
}

// IsExtensionMethod reports whether name obeys the official ACP `_` prefix rule.
func IsExtensionMethod(name string) bool { return extMethodRe.MatchString(name) }

var standardMethods = map[string]bool{
	"initialize": true, "session/new": true, "session/load": true,
	"session/resume": true, "session/list": true, "session/close": true,
	"session/delete": true, "session/set_title": true, "session/set_mode": true,
	"session/set_config_option": true, "session/prompt": true,
	"session/cancel": true, "session/update": true,
	"session/request_permission": true, "session/approval_resolve": true,
}

// IsKnownMethod reports whether name is a standard ACP method or an official
// `_com.wonderful/` extension. Non-conforming custom methods (e.g. `x.ai/...`)
// are rejected rather than silently accepted.
func IsKnownMethod(name string) bool {
	return standardMethods[name] || IsExtensionMethod(name)
}

// LengthWriter writes 4-byte big-endian length-prefixed frames.
type LengthWriter struct{ w io.Writer }

func NewLengthWriter(w io.Writer) *LengthWriter { return &LengthWriter{w: w} }

func (l *LengthWriter) WriteFrame(ctx context.Context, v any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if uint32(len(payload)) > MaxFrameBytes {
		return ErrFrameTooLarge
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	frame := make([]byte, 4+len(payload))
	copy(frame[:4], hdr[:])
	copy(frame[4:], payload)
	_, err = l.w.Write(frame)
	return err
}

type readChunk struct {
	data []byte
	err  error
}

// LengthReader owns one background reader goroutine so a context cancellation
// never abandons bytes read from the underlying stream: every chunk remains
// queued in order and is consumed by the next ReadFrame call.
type LengthReader struct {
	r         io.Reader
	chunks    chan readChunk
	done      chan struct{}
	startOnce sync.Once
	closeOnce sync.Once
	buf       []byte
}

func NewLengthReader(r io.Reader) *LengthReader {
	return &LengthReader{
		r:      r,
		chunks: make(chan readChunk, 4),
		done:   make(chan struct{}),
	}
}

// Close stops the background reader goroutine (idempotent).
func (l *LengthReader) Close() { l.closeOnce.Do(func() { close(l.done) }) }

// Buffered returns the number of retained bytes (used by fault-injection tests).
func (l *LengthReader) Buffered() int { return len(l.buf) }

func (l *LengthReader) start() {
	l.startOnce.Do(func() {
		go func() {
			for {
				b := make([]byte, 32*1024)
				n, err := l.r.Read(b)
				c := readChunk{data: append([]byte(nil), b[:n]...), err: err}
				select {
				case l.chunks <- c:
				case <-l.done:
					return
				}
				if err != nil {
					return
				}
			}
		}()
	})
}

func (l *LengthReader) ReadFrame(ctx context.Context) (json.RawMessage, error) {
	l.start()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(l.buf) >= 4 {
			n := binary.BigEndian.Uint32(l.buf[:4])
			if n > MaxFrameBytes {
				return nil, ErrFrameTooLarge
			}
			if uint64(len(l.buf)) >= uint64(4)+uint64(n) {
				payload := append(json.RawMessage(nil), l.buf[4:4+n]...)
				l.buf = append([]byte(nil), l.buf[4+n:]...)
				return payload, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case c := <-l.chunks:
			if len(c.data) > 0 {
				l.buf = append(l.buf, c.data...)
			}
			if c.err != nil {
				if len(l.buf) == 0 {
					return nil, c.err
				}
				// Deliver any complete frame first; subsequent calls see the error.
				if len(l.buf) >= 4 {
					n := binary.BigEndian.Uint32(l.buf[:4])
					if n > MaxFrameBytes {
						return nil, ErrFrameTooLarge
					}
					if uint64(len(l.buf)) >= uint64(4)+uint64(n) {
						payload := append(json.RawMessage(nil), l.buf[4:4+n]...)
						l.buf = append([]byte(nil), l.buf[4+n:]...)
						return payload, nil
					}
				}
				return nil, c.err
			}
		}
	}
}

// LineReader reads NDJSON frames (one JSON object per line, no embedded newlines).
type LineReader struct{ sc *bufio.Scanner }

func NewLineReader(r io.Reader) *LineReader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), int(MaxFrameBytes))
	return &LineReader{sc: sc}
}

func (l *LineReader) ReadFrame(ctx context.Context) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !l.sc.Scan() {
		if err := l.sc.Err(); err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
	b := l.sc.Bytes()
	if uint32(len(b)) > MaxFrameBytes {
		return nil, ErrFrameTooLarge
	}
	return append(json.RawMessage(nil), b...), nil
}

// LineWriter writes NDJSON frames.
type LineWriter struct{ w *bufio.Writer }

func NewLineWriter(w io.Writer) *LineWriter { return &LineWriter{w: bufio.NewWriter(w)} }

func (l *LineWriter) WriteFrame(ctx context.Context, v any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if uint32(len(payload)) > MaxFrameBytes {
		return ErrFrameTooLarge
	}
	if _, err := l.w.Write(payload); err != nil {
		return err
	}
	if err := l.w.WriteByte('\n'); err != nil {
		return err
	}
	return l.w.Flush()
}

// SyncWriter serialises concurrent WriteFrame calls at frame granularity so
// goroutines never interleave bytes on the wire.
type SyncWriter struct {
	mu sync.Mutex
	w  FrameWriter
}

func NewSyncWriter(w FrameWriter) *SyncWriter { return &SyncWriter{w: w} }

func (s *SyncWriter) WriteFrame(ctx context.Context, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.WriteFrame(ctx, v)
}
