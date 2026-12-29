// Package app wires the wf.server.v1 client transport to the pure TUI reducers
// and renderers (issues 0819–0830). It never imports server or root internals:
// all communication happens through wf.server.v1 JSON-RPC frames.
package app

import (
	"context"
	"encoding/json"
	"os"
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

// PromptTimeout is the long-turn budget for session/prompt (0844): clients must
// not cut off a server turn at the short control-RPC deadline.
const PromptTimeout = 15 * time.Minute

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
	// 0840: zero-friction launch intents consumed on the first successful sync.
	Cwd           string
	StartNew      bool
	ResumeSession string
	InitialPrompt string
	// 0842: injectable clipboard writer (defaults to pbcopy / wl-copy / xclip / xsel).
	CopyFunc func(string) error
}

type paletteKind int

const (
	paletteNone paletteKind = iota
	paletteSlash
	paletteAt
	paletteArg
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

	// 0836: per-session queued follow-up previews for the live-turn badge.
	followUps map[string][]string

	// 0838: 1.5s Ctrl+C confirmation window (unix milliseconds).
	quitArmedUntil int64

	// 0840: pending dashboard draft and auto-submitted first prompt.
	dashDraft     string
	pendingPrompt string

	// 0841: interactive /model, /effort and /theme picker modal.
	picker       *pickerModal
	effort       string
	modelCatalog []pickerItem
	argBox       *pickerModal

	// 0842: inline Ctrl+F transcript search state.
	searchActive  bool
	searchQuery   string
	searchMatches []int
	searchIndex   int

	// 0856: full screen clear requested on Dashboard↔Session view switches.
	viewClearPending bool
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
		followUps: map[string][]string{}, subagentSelected: -1,
	}
	if cfgErr != nil {
		m.pushError(cfgErr)
	}
	return m
}

// State returns the current pure reducer state (read-only for callers).
func (m *Model) State() *reducer.UiState { return m.state }

// ScrollTop reports the current transcript viewport offset (0850).
func (m *Model) ScrollTop() int { return m.scrollTop }

// PromptFocused reports whether keystrokes are routed to the prompt (0850).
func (m *Model) PromptFocused() bool { return m.promptFocused }

// FollowTail reports whether the transcript view is pinned to the tail (0850).
func (m *Model) FollowTail() bool { return m.followTail }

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

// promptCtx bounds a long-lived session/prompt turn (15m, matching the server's
// turn budget) and cancels it immediately when the client closes (0844).
func (m *Model) promptCtx() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), PromptTimeout)
	go func() {
		select {
		case <-m.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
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
	prev := m.state.View
	next, _ := reducer.Reduce(m.state, msg)
	m.state = next
	m.markViewChange(prev, next.View)
}

// setView switches the top-level view without mutating the previous state.
func (m *Model) setView(v reducer.ViewKind) {
	prev := m.state.View
	next := *m.state
	next.View = v
	m.state = &next
	m.markViewChange(prev, next.View)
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
			continue
		}
		delete(m.turnStart, sid)
		// 0836: queued follow-up badges belong to the active turn only.
		delete(m.followUps, sid)
	}
	for sid := range m.turnStart {
		if _, ok := m.state.Roster[sid]; !ok {
			delete(m.turnStart, sid)
		}
	}
	for sid := range m.followUps {
		if row, ok := m.state.Roster[sid]; !ok || row.Activity != "working" {
			delete(m.followUps, sid)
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
