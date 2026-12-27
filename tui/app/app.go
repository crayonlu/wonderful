// Package app wires the wf.server.v1 client transport to the pure TUI reducers
// and renderers (issues 0819–0830). It never imports server or root internals:
// all communication happens through wf.server.v1 JSON-RPC frames.
package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/commands"
	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/rewind"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
	"github.com/crayonlu/wonderful/tui/view"
)

// themeCycle is the closed set of named palettes cycled by /theme.
var themeCycle = []string{"wonderful-night", "wonderful-day", "tokyo-night", "terminal"}

// Config configures the C/S TUI application.
type Config struct {
	SocketPath string
	Token      string
	// ServerBin is an optional wf-server binary to spawn when no server is
	// listening (defaults to WF_SERVER_BIN, a sibling wf-server, or PATH).
	ServerBin string
	Theme     theme.Theme
	Size      view.Size
	// Clock is an optional clock used for turn timers and delete confirmation;
	// when nil, time.Now is used.
	Clock func() time.Time
	// EnableSkillDiscovery enables the skill.list op call during syncOnReady.
	// It is opt-in because servers that do not attach a live skills seam may
	// fail on that op; WF_TUI_SKILLS=1 enables it from the CLI.
	EnableSkillDiscovery bool
}

type paletteKind int

const (
	paletteNone paletteKind = iota
	paletteSlash
	paletteAt
)

// Model is the bubbletea model for the connected C/S TUI.
type Model struct {
	cfg       Config
	uiConfig  config.File
	tr        *client.Transport
	state     *reducer.UiState
	cache     *transcript.RenderCache
	size      view.Size
	selected  int // row index into dashboard.BuildDashboardRows output
	perm      *prompt.PermissionModalModel
	ask       *prompt.AskModalModel
	plan      *planreview.PlanReviewModalModel
	rewind    *rewind.UIState
	rewindID  string
	acpReqIDs map[string]json.RawMessage
	errors    []string
	notice    string
	synced    bool
	done      chan struct{}
	closeOnce sync.Once

	// 0828: ui config, focus layer and per-session turn timers.
	vimMode       bool
	themeName     string
	promptFocused bool
	scrollTop     int
	followTail    bool
	turnStart     map[string]time.Time

	// Visual polish: per-session rune cursor, demand-driven spinner and overlays.
	cursorPos    map[string]int
	spinnerFrame int
	tickRunning  bool
	headless     bool
	helpOpen     bool
	composerTop  int

	// 0829: per-session drafts/history and the server op/skill catalogue.
	drafts          *prompt.DraftStore
	availableOps    map[string]bool
	skills          []skillSpec
	paletteKind     paletteKind
	paletteSelected int
	palette         []rankedCommand
	atCands         []commands.FileMatch

	// 0823: dashboard interaction state.
	dashFocus        dashboard.FocusZone
	dashPeek         bool
	dashPreview      bool
	dashSearch       bool
	dashFilter       string
	dashGrouping     dashboard.Grouping
	dashCollapsed    map[string]bool
	dashExpandedMore map[string]bool
	dashPinned       map[string]bool
	dashPinnedOrder  []string
	deleteArmedID    string
	deleteArmedUntil int64
	dashVisible      []string
	dashDetailIndex  int

	// 0830: selected subagent activity card in the parent detail view.
	subagentSelected int
}

// New creates a connected C/S TUI model. Call Close when the program exits.
func New(cfg Config) *Model {
	uiCfg, cfgErr := loadUIConfig(os.Getenv)
	if cfgErr != nil {
		uiCfg = config.Default()
	}
	if cfg.EnableSkillDiscovery || os.Getenv("WF_TUI_SKILLS") == "1" {
		cfg.EnableSkillDiscovery = true
	}
	if cfg.Theme.FG == "" {
		cfg.Theme = theme.Detect(os.Getenv, theme.DetectLevel(os.Getenv))
	}
	if uiCfg.UI.Theme != "" && uiCfg.UI.Theme != "auto" {
		cfg.Theme = theme.Resolve(uiCfg.UI.Theme, os.Getenv, theme.DetectLevel(os.Getenv))
	}
	themeName := uiCfg.UI.Theme
	if themeName == "" || themeName == "auto" {
		themeName = detectThemeName(cfg.Theme, os.Getenv)
	}
	cfg.SocketPath = resolveSocket(cfg.SocketPath)
	cfg.ServerBin = ResolveServerBin(cfg.ServerBin)
	var tokenMu sync.Mutex
	currentToken := cfg.Token
	tokenFunc := func() string {
		tokenMu.Lock()
		defer tokenMu.Unlock()
		if currentToken != "" {
			return currentToken
		}
		return readTokenFile(cfg.SocketPath)
	}
	tr := client.New(client.Config{
		SocketPath: cfg.SocketPath,
		TokenFunc:  tokenFunc,
		Reconnect:  client.ReconnectPolicy{Base: 100 * time.Millisecond, Max: 2 * time.Second},
		ConnectOrSpawn: func(ctx context.Context) (string, string, error) {
			sock, tok, err := ConnectOrSpawn(ctx, cfg.SocketPath, cfg.ServerBin)
			if err == nil {
				tokenMu.Lock()
				if sock != "" {
					cfg.SocketPath = sock
				}
				if tok != "" {
					currentToken = tok
				}
				tokenMu.Unlock()
			}
			return sock, tok, err
		},
	})
	m := &Model{
		cfg: cfg, uiConfig: uiCfg, tr: tr, state: reducer.NewState(),
		cache: transcript.NewRenderCache(), size: cfg.Size,
		acpReqIDs: map[string]json.RawMessage{}, done: make(chan struct{}),
		vimMode: uiCfg.UI.VimMode, themeName: themeName, followTail: true,
		turnStart: map[string]time.Time{}, drafts: prompt.NewDraftStore(),
		cursorPos: map[string]int{}, dashCollapsed: map[string]bool{},
		dashExpandedMore: map[string]bool{}, dashPinned: map[string]bool{},
		subagentSelected: -1,
	}
	if cfgErr != nil {
		m.pushError(cfgErr)
	}
	return m
}

// State returns the current pure reducer state (read-only for callers).
func (m *Model) State() *reducer.UiState { return m.state }

// Transport returns the underlying wf.server.v1 client transport.
func (m *Model) Transport() *client.Transport { return m.tr }

// SelectSession opens the named session in the detail view.
func (m *Model) SelectSession(sid string) {
	m.reduce(reducer.SelectSessionMsg{SessionID: sid})
	m.syncSessionState(sid)
}

func (m *Model) now() time.Time {
	if m.cfg.Clock != nil {
		return m.cfg.Clock()
	}
	return time.Now()
}

func loadUIConfig(get func(string) string) (config.File, error) {
	path := get("WF_TUI_CONFIG")
	if path == "" {
		if home, err := os.UserHomeDir(); err == nil {
			p := filepath.Join(home, ".wonderful", "tui.toml")
			if _, err := os.Stat(p); err == nil {
				path = p
			}
		}
	}
	if path == "" {
		return config.Default(), nil
	}
	return config.Load(path)
}

// detectThemeName resolves the display label for auto/WF_THEME selection.
func detectThemeName(th theme.Theme, get func(string) string) string {
	if name := strings.ToLower(strings.TrimSpace(get("WF_THEME"))); name != "" {
		if _, ok := theme.ByName(name); ok {
			return name
		}
	}
	switch th.Name {
	case "light":
		return "wonderful-day"
	case "terminal":
		return "terminal"
	case "mono":
		return "mono"
	default:
		return "wonderful-night"
	}
}

func resolveSocket(sock string) string {
	if sock != "" {
		return sock
	}
	return os.Getenv("WF_SERVER_SOCKET")
}

func readTokenFile(sock string) string {
	if tok := os.Getenv("WF_SERVER_TOKEN"); tok != "" {
		return tok
	}
	if sock == "" {
		sock = os.Getenv("WF_SERVER_SOCKET")
	}
	if sock == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(sock), "auth-token"))
	if err != nil {
		return ""
	}
	tok := strings.TrimSpace(string(b))
	if len(tok) > 512 {
		tok = tok[:512]
	}
	return tok
}

// Init starts the inbound and status pumps plus the demand-driven spinner tick.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.waitStatus(), m.waitInbound(), m.spinnerTickCmd())
}

func (m *Model) waitStatus() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-m.done:
			return nil
		case ev, ok := <-m.tr.Status():
			if !ok {
				return nil
			}
			return statusMsg{ev: ev}
		}
	}
}

func (m *Model) waitInbound() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-m.done:
			return nil
		case in, ok := <-m.tr.Inbound():
			if !ok {
				return nil
			}
			return inboundMsg{msg: in}
		}
	}
}

// Close stops the transport and all background pumps. It is idempotent.
func (m *Model) Close() error {
	m.closeOnce.Do(func() {
		close(m.done)
		if m.tr != nil {
			_ = m.tr.Close()
		}
	})
	return nil
}

func (m *Model) reduce(msg reducer.Msg) {
	next, _ := reducer.Reduce(m.state, msg)
	m.state = next
}

// setView switches the top-level view without mutating the previous state.
func (m *Model) setView(v reducer.ViewKind) {
	next := *m.state
	next.View = v
	m.state = &next
}

// selectSession updates the active session and view via the pure reducer.
func (m *Model) selectSession(sid string) {
	m.reduce(reducer.SelectSessionMsg{SessionID: sid})
}

func (m *Model) pushError(err error) {
	if err == nil {
		return
	}
	s := err.Error()
	if s == "" {
		return
	}
	m.errors = append(m.errors, s)
	if len(m.errors) > 3 {
		m.errors = m.errors[len(m.errors)-3:]
	}
}

func (m *Model) setNotice(s string) {
	m.notice = oneLineText(s)
}

func (m *Model) syncTurnTimers() {
	now := m.now()
	for sid, row := range m.state.Roster {
		if row.Activity == "working" {
			if _, ok := m.turnStart[sid]; !ok {
				m.turnStart[sid] = now
			}
		} else {
			delete(m.turnStart, sid)
		}
	}
	for sid := range m.turnStart {
		if _, ok := m.state.Roster[sid]; !ok {
			delete(m.turnStart, sid)
		}
	}
}

func (m *Model) turnSeconds(sid string) int64 {
	start, ok := m.turnStart[sid]
	if !ok {
		return 0
	}
	d := m.now().Sub(start)
	if d < 0 {
		return 0
	}
	return int64(d / time.Second)
}

// callCtx bounds every protocol call so a stalled server never hangs the UI.
func callCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}
