// Package client implements the TUI-side wf.server.v1 protocol client
// (issue 0819): 4-byte length-prefixed JSON-RPC framing, background reader
// and writer, id-matched pending calls, a bounded inbound queue, and
// automatic reconnect with per-connection generation isolation.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// ConnState is the coarse connection lifecycle state.
type ConnState int

const (
	ConnConnecting ConnState = iota
	ConnReady
	ConnReconnecting
	ConnClosed
)

func (s ConnState) String() string {
	switch s {
	case ConnConnecting:
		return "connecting"
	case ConnReady:
		return "ready"
	case ConnReconnecting:
		return "reconnecting"
	case ConnClosed:
		return "closed"
	}
	return "unknown"
}

// StatusEvent is published on the Status channel whenever the connection
// state changes. Generation increments on every successful (re)connect.
type StatusEvent struct {
	State      ConnState
	Generation uint64
	Attempt    int
	Err        error
}

// InboundKind discriminates messages delivered to the UI through Inbound().
type InboundKind int

const (
	// InboundNotification is a JSON-RPC notification from the server
	// (e.g. session/update, _com.wonderful/roster/changed).
	InboundNotification InboundKind = iota
	// InboundRequest is a server->client request that expects a response
	// (e.g. session/request_permission); answer it with Transport.Respond.
	InboundRequest
	// InboundResponseErr is an error response with no matching pending call
	// (for example a late response whose context already expired).
	InboundResponseErr
	// InboundLagged marks that the bounded inbound queue overflowed and some
	// notifications were dropped; the consumer should re-sync (session/load).
	InboundLagged
	// InboundSessionReload marks that the transport is about to issue a full
	// session/load replay for the session named in Params; the UI must clear
	// its cached transcript before applying the replay (0858).
	InboundSessionReload
)

// Inbound is one message from the server to the UI.
type Inbound struct {
	Kind   InboundKind
	Method string
	Params json.RawMessage
	ID     json.RawMessage // server request id for InboundRequest
	Err    *Error          // error payload for InboundResponseErr
}

// ErrorData carries the WFxxxx business error code inside error.data.
type ErrorData struct {
	Code string `json:"code"`
	Op   string `json:"op,omitempty"`
	Msg  string `json:"msg,omitempty"`
	Hint string `json:"hint,omitempty"`
}

// Error is the JSON-RPC error object with wonderful's typed business data.
type Error struct {
	Code    int       `json:"code"`
	Message string    `json:"message"`
	Data    ErrorData `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e.Data.Code != "" {
		msg := e.Message
		if rest, ok := strings.CutPrefix(msg, e.Data.Code+": "); ok {
			msg = strings.TrimSpace(rest)
		} else if rest, ok := strings.CutPrefix(msg, e.Data.Code+" "); ok {
			msg = strings.TrimSpace(rest)
		}
		return e.Data.Code + ": " + msg
	}
	return fmt.Sprintf("jsonrpc %d: %s", e.Code, e.Message)
}

var (
	// ErrDisconnected is returned to pending calls when the connection drops.
	ErrDisconnected = errors.New("tui client: disconnected")
	// ErrClosed is returned after Close.
	ErrClosed = errors.New("tui client: closed")
)

// ReconnectPolicy bounds the exponential backoff between reconnect attempts.
type ReconnectPolicy struct {
	Base        time.Duration // first backoff (default 100ms)
	Max         time.Duration // backoff ceiling (default 5s)
	Jitter      float64       // +/- fraction (default 0.2)
	MaxAttempts int           // 0 = retry forever
}

func (p ReconnectPolicy) withDefaults() ReconnectPolicy {
	if p.Base <= 0 {
		p.Base = 100 * time.Millisecond
	}
	if p.Max <= 0 {
		p.Max = 5 * time.Second
	}
	if p.Max < p.Base {
		p.Max = p.Base
	}
	if p.Jitter < 0 {
		p.Jitter = 0
	}
	if p.Jitter == 0 {
		p.Jitter = 0.2
	}
	return p
}

// DialFunc opens one transport connection (default: unix socket).
type DialFunc func(ctx context.Context, socketPath string) (net.Conn, error)

// Config configures a Transport.
type Config struct {
	// SocketPath is the Unix socket of wf-server (unused when Dial is set).
	SocketPath string
	// Token is the auth token sent in initialize _meta["com.wonderful/auth"].
	Token string
	// TokenFunc, when set, provides the auth token at each handshake attempt
	// so a restarted server that rotated its token file is picked up.
	TokenFunc func() string
	// ClientCapabilities is advertised in initialize (e.g. {"subagents": {}}).
	ClientCapabilities map[string]any
	// InboundBuffer bounds the Inbound channel (default 256).
	InboundBuffer int
	// WriteQueue bounds the outbound write queue (default 256).
	WriteQueue int
	// Reconnect controls backoff. Zero value uses the documented defaults.
	Reconnect ReconnectPolicy
	// Dial overrides how connections are opened (tests / net.Pipe).
	Dial DialFunc
	// ConnectOrSpawn is invoked after the third consecutive failure to bring
	// up an on-demand server (issue 0818). It may return a new socket/token.
	ConnectOrSpawn func(ctx context.Context) (socketPath, token string, err error)
	// BeforeDeliver is a fault-injection seam invoked after a frame is decoded
	// on connection gen and before it is offered to Inbound (issue 0831).
	BeforeDeliver func(gen uint64)
	// HandshakeTimeout bounds the initialize exchange (default 10s).
	HandshakeTimeout time.Duration
}

// ServerInfo mirrors the fields the client keeps from the initialize result.
type ServerInfo struct {
	ProtocolVersion int
	PID             int
	BinaryVersion   string
}
