// Package app wires the TUI layers into a working client: it connects (or
// spawns) wf-server, subscribes to the roster, reduces session events, renders
// the dashboard / session detail and answers permission & ask prompts.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// Config configures the TUI application.
type Config struct {
	SocketPath string
	Token      string
	ServerBin  string // wf-server binary to spawn when no server is running
	Theme      string
	VimMode    bool
	StatusLine []string
}

// App is the pure-ish TUI state machine; the terminal loop only feeds keys and
// frames.
type App struct {
	cfg Config
	tr  *client.Transport
	ux  dashboard.UXState

	view       string // dashboard | session
	active     string
	draft      string
	cache      *transcript.RenderCache
	width      int
	height     int
	quit       bool
	err        string
	permission *prompt.PermissionModalModel
	permReqID  json.RawMessage
	ask        *prompt.AskModalModel
	askID      string
	th         theme.Theme
	now        func() time.Time
}

// New connects (or spawns) the server and subscribes to the roster.
func New(cfg Config) (*App, error) {
	tr, err := connect(cfg)
	if err != nil {
		return nil, err
	}
	a := &App{
		cfg: cfg, tr: tr, ux: dashboard.NewUXState(), view: "dashboard",
		cache: transcript.NewRenderCache(), width: 80, height: 24, now: time.Now,
		th: theme.Resolve(cfg.Theme, os.Getenv, theme.DetectLevel(os.Getenv)),
	}
	a.ux.PreviewEnabled = true
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tr.Call(ctx, "_com.wonderful/roster/subscribe", nil, nil)
	a.refreshRoster(ctx)
	return a, nil
}

// NewOffline returns an app with no server connection (the dashboard renders
// with an error banner). It keeps the binary usable when no server is running.
func NewOffline(errText string) *App {
	a := &App{
		ux: dashboard.NewUXState(), view: "dashboard", cache: transcript.NewRenderCache(),
		width: 80, height: 24, now: time.Now, err: errText,
		th: theme.Resolve(os.Getenv("WF_THEME"), os.Getenv, theme.DetectLevel(os.Getenv)),
	}
	a.ux.PreviewEnabled = true
	return a
}

// Close releases the transport.
func (a *App) Close() {
	if a.tr != nil {
		a.tr.Close()
	}
}

// Quit reports whether the user asked to exit.
func (a *App) Quit() bool { return a.quit }

// Error returns the last error to display ("" when none).
func (a *App) Error() string { return a.err }

func connect(cfg Config) (*client.Transport, error) {
	sock := cfg.SocketPath
	if sock == "" {
		sock = os.Getenv("WF_SERVER_SOCKET")
	}
	if sock == "" {
		home, _ := os.UserHomeDir()
		sock = filepath.Join(home, ".wonderful", "server", "server.sock")
	}
	dir := filepath.Dir(sock)
	token := cfg.Token
	if token == "" {
		if b, err := os.ReadFile(filepath.Join(dir, "auth-token")); err == nil {
			token = strings.TrimSpace(string(b))
		}
	}
	mk := func() *client.Transport {
		return client.New(client.Config{
			SocketPath: sock, Token: token,
			ClientCapabilities: map[string]any{"subagents": map[string]any{}},
		})
	}
	tr := mk()
	if _, statErr := os.Stat(sock); statErr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		_, err := tr.WaitReady(ctx)
		cancel()
		if err == nil {
			return tr, nil
		}
	}
	tr.Close()
	// Spawn an on-demand server (0818 semantics) and retry.
	bin := cfg.ServerBin
	if bin == "" {
		bin = findServerBinary()
	}
	if bin == "" {
		return nil, errors.New("wf-server not found (start one or put it on PATH)")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "--socket", sock, "--relay-on-demand", "--relay-idle-exit", "5m")
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, rerr := os.ReadFile(filepath.Join(dir, "auth-token")); rerr == nil && len(b) > 0 {
			cfg.Token = strings.TrimSpace(string(b))
			t2 := mk()
			t2.Close()
			t2 = client.New(client.Config{SocketPath: sock, Token: cfg.Token,
				ClientCapabilities: map[string]any{"subagents": map[string]any{}}})
			cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, werr := t2.WaitReady(cctx)
			ccancel()
			if werr == nil {
				return t2, nil
			}
			t2.Close()
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("wf-server did not become ready")
}

func findServerBinary() string {
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "wf-server")
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if p, err := exec.LookPath("wf-server"); err == nil {
		return p
	}
	return ""
}

func (a *App) refreshRoster(ctx context.Context) {
	var out struct {
		Entries []reducer.RosterRow `json:"entries"`
	}
	if err := a.tr.Call(ctx, "_com.wonderful/roster/list", nil, &out); err != nil {
		a.err = err.Error()
		return
	}
	a.reduce(reducer.RosterChangedMsg{Upserts: out.Entries})
}

// reduce applies one reducer message to the embedded UI state.
func (a *App) reduce(msg reducer.Msg) {
	next, _ := reducer.Reduce(&a.ux.UiState, msg)
	a.ux.UiState = *next
}

// Resize records the terminal size.
func (a *App) Resize(w, h int) {
	if w < 20 {
		w = 20
	}
	if h < 5 {
		h = 5
	}
	a.width, a.height = w, h
}

// Drain consumes pending inbound frames (non-blocking).
func (a *App) Drain() {
	if a.tr == nil {
		return
	}
	for {
		select {
		case in, ok := <-a.tr.Inbound():
			if !ok {
				return
			}
			a.handleInbound(in)
		default:
			return
		}
	}
}

func (a *App) handleInbound(in client.Inbound) {
	gen := a.tr.Generation()
	switch in.Method {
	case "session/update":
		var p struct {
			SessionID string          `json:"sessionId"`
			Update    json.RawMessage `json:"update"`
			Meta      struct {
				Seq uint64 `json:"com.wonderful/seq"`
			} `json:"_meta"`
		}
		if json.Unmarshal(in.Params, &p) != nil || p.SessionID == "" {
			return
		}
		a.reduce(reducer.ServerUpdateMsg{
			SessionID: p.SessionID, Update: p.Update, Seq: p.Meta.Seq, Generation: gen,
		})
	case "_com.wonderful/roster/changed":
		var p struct {
			Upserted []reducer.RosterRow `json:"upserted"`
			Removed  []string            `json:"removed"`
		}
		if json.Unmarshal(in.Params, &p) == nil {
			a.reduce(reducer.RosterChangedMsg{Upserts: p.Upserted, Removed: p.Removed})
		}
	case "_com.wonderful/interaction/requested":
		a.handleInteractionRequested(in)
	case "session/request_permission":
		a.openPermission(in)
	}
}

func (a *App) handleInteractionRequested(in client.Inbound) {
	var p struct {
		SessionID   string          `json:"sessionId"`
		Interaction json.RawMessage `json:"interaction"`
	}
	if json.Unmarshal(in.Params, &p) != nil {
		return
	}
	var inter struct {
		ID      string          `json:"interactionId"`
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	}
	_ = json.Unmarshal(p.Interaction, &inter)
	if inter.Kind != "ask" {
		return
	}
	var payload struct {
		Questions []prompt.AskQuestion `json:"questions"`
	}
	if json.Unmarshal(inter.Payload, &payload) != nil || len(payload.Questions) == 0 {
		return
	}
	m := prompt.NewAskModal(inter.ID, p.SessionID, payload.Questions)
	a.ask = &m
	a.askID = inter.ID
}

func (a *App) openPermission(in client.Inbound) {
	var p struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string `json:"toolCallId"`
			Title      string `json:"title"`
			Kind       string `json:"kind"`
			Locations  []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"toolCall"`
		Options []prompt.PermissionOption `json:"options"`
		Meta    struct {
			InteractionID string `json:"com.wonderful/interactionId"`
		} `json:"_meta"`
	}
	if json.Unmarshal(in.Params, &p) != nil {
		return
	}
	var locs []string
	for _, l := range p.ToolCall.Locations {
		locs = append(locs, l.Path)
	}
	m := prompt.PermissionModalModel{
		InteractionID: p.Meta.InteractionID, SessionID: p.SessionID,
		ToolCallID: p.ToolCall.ToolCallID, Title: p.ToolCall.Title, Kind: p.ToolCall.Kind,
		Locations: locs, Options: p.Options,
	}
	a.permission = &m
	a.permReqID = append(json.RawMessage(nil), in.ID...)
}
