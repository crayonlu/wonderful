// Package app wires the wf.server.v1 client transport to the pure TUI reducers
// and renderers (issues 0819–0830). It never imports server or root internals:
// all communication happens through wf.server.v1 JSON-RPC frames.
package app

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/commands"
	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/keybinds"
	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/rewind"
	"github.com/crayonlu/wonderful/tui/settings"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
	"github.com/crayonlu/wonderful/tui/view"
)

// PromptTimeout is the long-turn budget for session/prompt (0844): clients must
// not cut off a server turn at the short control-RPC deadline.
const PromptTimeout = 15 * time.Minute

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
	// PasteMediaFunc optionally overrides Alt+V clipboard reads (tests inject this
	// so they never read the real desktop clipboard). Returns PNG bytes, fallback
	// text, or an error.
	PasteMediaFunc func(ctx context.Context) ([]byte, string, error)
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
	errorSeq  uint64 // 0860: increments on every pushError to guard idle clearing
	notice    string
	synced    bool
	done      chan struct{}
	closeOnce sync.Once

	// 0860: per-session activity/error sequence tracking for error ribbon lifecycle.
	lastActivity map[string]string
	turnErrorSeq map[string]uint64

	// 0828: ui config, focus layer and per-session turn timers.
	vimMode       bool
	promptFocused bool
	scrollTop     int
	followTail    bool
	turnStart     map[string]time.Time

	// Visual polish: per-session rune cursor, demand-driven spinner and overlays.
	cursorPos        map[string]int
	spinnerFrame     int
	tickRunning      bool
	headless         bool
	helpOpen         bool
	helpFilter       string
	helpScroll       int
	historyOpen      bool
	historyIndex     int
	historyPrevDraft string
	composerTop      int

	// 0829: per-session drafts/history and the server op/skill catalogue.
	drafts              *prompt.DraftStore
	availableOps        map[string]bool
	skills              []skillSpec
	paletteKind         paletteKind
	paletteQuery        string
	paletteSelected     int
	palette             []rankedCommand
	palettePrevDraft    string
	palettePrevDraftSet bool
	atCands             []commands.FileMatch

	// 0823: dashboard interaction state.
	dashFocus             dashboard.FocusZone
	dashRowY              map[int]int
	dashPeek              bool
	dashPreview           bool
	dashSearch            bool
	dashFilter            string
	dashGrouping          dashboard.Grouping
	dashCollapsed         map[string]bool
	dashExpandedMore      map[string]bool
	dashPinned            map[string]bool
	dashPinnedOrder       []string
	deleteArmedID         string
	deleteArmedUntil      int64
	deleteSlashArmedSID   string
	deleteSlashArmedUntil int64
	dashDeleteMsg         string
	dashDeleteMsgUntil    int64
	dashRenameSID         string
	dashRenameText        string
	dashRenamePos         int
	newKeyArmedUntil      int64
	quitKeyArmedUntil     int64
	dashVisible           []string
	dashDetailIndex       int

	// 0830: selected subagent activity card in the parent detail view.
	subagentSelected int

	// 0836: per-session queued follow-up previews for the live-turn badge.
	followUps map[string][]string

	// 0838: 1.5s Ctrl+C confirmation window (unix milliseconds).
	quitArmedUntil int64

	// 0840: pending dashboard draft and auto-submitted first prompt.
	dashDraft     string
	dashCursor    int
	pendingPrompt string

	// Reuse a successful catalogue for inline completion in the same session.
	picker         *pickerModal
	effort         string
	argBox         *pickerModal
	modelCatalog   []pickerItem
	catalogSession string

	// 0842: inline Ctrl+F transcript search state.
	searchActive          bool
	searchQuery           string
	searchMatches         []int
	searchIndex           int
	searchPrevPromptFocus bool
	searchPrevScrollTop   int
	searchPrevFollowTail  bool

	// 0856: full screen clear requested on Dashboard↔Session view switches.
	viewClearPending bool

	// 0877–0882: session prompt/scrollback UX overlays and modes.
	shellMode       bool
	blockViewerOpen bool
	blockViewerText string
	queueOpen       bool
	todosOpen       bool
	rawMarkdown     bool
	planMode        bool

	// Overlay hit-test bounds recorded each frame for mouse click/wheel.
	// paletteRowY and modalRowY map screen row Y → item index.
	modalBounds        overlayBounds
	paletteBounds      overlayBounds
	paletteRowY        map[int]int
	modalRowY          map[int]int
	permDetailRows     int
	transcriptRowEntry map[int]string
	blockViewerScroll  int

	// Grok-compatible TUI preferences and overlays.
	vimSetting           string
	promptVimNormal      bool
	compactMode          bool
	showThinkingBlocks   bool
	toolDensity          string
	toolExpandedExplicit map[string]bool
	pageFlipOnSend       bool
	pinnedSendTop        bool
	multilineDefault     bool
	followUpBehavior     string
	doubleEscape         string
	lastEmptyEscAt       int64
	lastEmptyEscSID      string
	scrollLines          int
	scrollSpeed          int
	wheelRemainder       float64
	invertScroll         bool
	shortcutHints        string
	singleCtrlCQuit      bool
	defaultSelectedPerm  string
	maxThoughtsWidth     int
	tabWidth             int

	// External status_line command row state.
	statusLineType          string
	statusLineCommand       string
	statusLinePadding       int
	statusLineRefreshSec    int
	statusLineLines         []string
	statusLineRunning       bool
	statusLineLastSig       string
	statusLineLastRun       time.Time
	statusLineTimerArmed    bool
	statusLineDebounceArmed bool

	keybinds *keybinds.Bindings

	// /settings modal state.
	settings                *settings.State
	settingsScreenClick     map[int]int
	settingsBounds          overlayBounds
	settingsCloseX0         int
	settingsCloseX1         int
	settingsScrollFlow      int
	settingsStatusMsg       string
	settingsStatusErr       bool
	settingsSavedAt         time.Time
	tuiConfigPath           string
	scrollMode              string
	outerHPad               int
	maxContentWidth         int
	maxContentWidthExplicit bool

	// Media attachments and native image previews (ADR-0011).
	hoverPreviewOn    bool
	promptAttachments map[string][]string
	liveChipSpans     []attachmentChipSpan
	liveScreenStartY  int
	chipSpans         []attachmentChipSpan
	hoverX, hoverY    int
	hoverKey          string
	hoverCard         *imagePreviewCard
	imgViewer         *imagePreviewCard
	imgCache          map[string]image.Image
	imgInflight       map[string]bool
	imgTempDir        string
	imgSupport        *tea.ImageSupportMsg
	lastRenderedLines []string
	viewerCloseX0     int
	viewerCloseX1     int
	viewerBtnY        int
	viewerOpenX0      int
	viewerOpenX1      int
	viewerCopyX0      int
	viewerCopyX1      int
	viewerPathX0      int
	viewerPathX1      int
	viewerImgRect     *image.Rectangle
	hoverImgRect      *image.Rectangle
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
	if cfg.Theme.Name == "" || uiCfg.UI.ThemeExplicit || uiCfg.UI.Theme != "terminal" {
		cfg.Theme = config.ResolveTheme(uiCfg.UI, os.Getenv)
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
		size:      cfg.Size,
		acpReqIDs: map[string]json.RawMessage{}, done: make(chan struct{}),
		vimMode: uiCfg.UI.VimMode, followTail: true,
		turnStart: map[string]time.Time{}, drafts: prompt.NewDraftStore(),
		cursorPos: map[string]int{}, dashCollapsed: map[string]bool{},
		dashExpandedMore: map[string]bool{}, dashPinned: map[string]bool{},
		followUps: map[string][]string{}, subagentSelected: -1,
		lastActivity: map[string]string{}, turnErrorSeq: map[string]uint64{},
	}
	m.applyUIPreferences(uiCfg)
	m.cache = m.newTranscriptCache()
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
	return tea.Batch(m.waitStatus(), m.waitInbound(), m.spinnerTickCmd(), m.statusLineTimerCmd())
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
		if m.imgTempDir != "" {
			_ = os.RemoveAll(m.imgTempDir)
		}
	})
	return nil
}

func (m *Model) reduce(msg reducer.Msg) {
	prev := m.state.View
	next, _ := reducer.Reduce(m.state, msg)
	if _, changed := msg.(reducer.RosterChangedMsg); changed {
		if sid := m.catalogSession; sid != "" {
			current := next.Roster[sid].ModelID
			if current != "" && current != m.state.Roster[sid].ModelID {
				m.ensureCatalogModel(current)
			}
		}
		if p := m.modelChooser(); p != nil {
			p.Current = next.Roster[p.SessionID].ModelID
		}
	}
	m.state = next
	m.markViewChange(prev, next.View)
}

// setView switches the top-level view without mutating the previous state.
func (m *Model) setView(v reducer.ViewKind) {
	prev := m.state.View
	next := *m.state
	next.View = v
	m.state = &next
	m.promptVimNormal = false
	m.markViewChange(prev, next.View)
}

// selectSession updates the active session and view via the pure reducer.
func (m *Model) selectSession(sid string) {
	m.reduce(reducer.SelectSessionMsg{SessionID: sid})
}
