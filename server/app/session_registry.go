package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrun"
)

// SessionHandle exposes a loaded session's runtime and metadata.
type SessionHandle struct {
	EntryID string
	Runtime wfrun.TurnDriver
	Cwd     string
	Title   string
}

type sessEntry struct {
	id        string
	cwd       string
	title     string
	model     string
	loading   chan struct{}
	drv       wfrun.TurnDriver
	err       error
	createdAt int64
	lastTouch atomic.Int64
}

// SessionRegistry owns every resident session runtime (issue 0813).
type SessionRegistry struct {
	mu           sync.Mutex
	entries      map[string]*sessEntry
	closed       map[string]bool // explicitly closed/deleted from active table
	terminal     map[string]string
	opts         Options
	sessionDir   string
	baseCfg      string
	seams        func(string) wfrun.SessionSeams
	nextID       atomic.Uint64
	createdTotal atomic.Int32 // runtime construction count (for singleflight tests)
	onLifecycle  func()
}

func newSessionRegistry(opts Options, sessionDir, baseCfg string, onLifecycle func()) *SessionRegistry {
	return &SessionRegistry{
		entries: map[string]*sessEntry{}, closed: map[string]bool{}, terminal: map[string]string{},
		opts: opts, sessionDir: sessionDir, baseCfg: baseCfg, onLifecycle: onLifecycle,
	}
}

// New creates a brand-new session id (or uses meta.sessionId when non-existing)
// for an absolute, existing cwd (ACP session/new contract).
func (r *SessionRegistry) New(ctx context.Context, cwd string, meta map[string]any, model string) (string, error) {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return "", RPCError(-32602, "WF4100", "session.new", "cwd must be an absolute path")
	}
	st, err := os.Stat(cwd)
	if err != nil || !st.IsDir() {
		return "", RPCError(-32602, "WF4100", "session.new", "cwd directory does not exist")
	}
	id := ""
	if meta != nil {
		id, _ = meta["sessionId"].(string)
	}
	if id == "" {
		id = fmt.Sprintf("s-%d-%d", nowMillis(), r.nextID.Add(1))
	}
	if !isValidSessionID(id) {
		return "", RPCError(-32602, "WF4100", "session.new", "invalid sessionId format")
	}
	r.mu.Lock()
	if _, exists := r.entries[id]; exists {
		r.mu.Unlock()
		return "", RPCError(-32602, "WF4100", "session.new", "session already exists")
	}
	r.mu.Unlock()
	// Open a persistent runtime so session is immediately resident and idle.
	title := ""
	if meta != nil {
		title, _ = meta["title"].(string)
	}
	if _, err := r.ensureRuntime(ctx, id, cwd, title, model, true); err != nil {
		return "", err
	}
	return id, nil
}

func (r *SessionRegistry) Get(id string) (SessionHandle, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok || e.drv == nil {
		return SessionHandle{}, false
	}
	return SessionHandle{EntryID: id, Runtime: e.drv, Cwd: e.cwd, Title: e.title}, true
}

func (r *SessionRegistry) Driver(id string) (wfrun.TurnDriver, bool) {
	for {
		r.mu.Lock()
		e, ok := r.entries[id]
		if !ok {
			r.mu.Unlock()
			return nil, false
		}
		if ch := e.loading; ch != nil {
			r.mu.Unlock()
			<-ch
			continue // reload: the entry may have been replaced or removed
		}
		drv := e.drv
		r.mu.Unlock()
		if drv == nil {
			return nil, false
		}
		return drv, true
	}
}

// ensureRuntime loads a session at most once even under concurrent callers.
func (r *SessionRegistry) ensureRuntime(ctx context.Context, id, cwd, title, model string, allowNew bool) (*sessEntry, error) {
	r.mu.Lock()
	if e, ok := r.entries[id]; ok {
		ch := e.loading
		r.mu.Unlock()
		if ch != nil {
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		r.mu.Lock()
		err := e.err
		r.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return e, nil
	}
	if !allowNew {
		// Must exist on disk.
		if _, err := os.Stat(filepath.Join(r.sessionDir, id+".db")); err != nil {
			r.mu.Unlock()
			return nil, RPCError(-32602, "WF4100", "session.load", "unknown session "+id)
		}
	}
	e := &sessEntry{id: id, cwd: cwd, title: title, model: model, loading: make(chan struct{}), createdAt: nowMillis()}
	r.entries[id] = e
	r.mu.Unlock()

	drv, err := r.openDriver(ctx, e)
	resolved := ""
	if err == nil && e.model == "" {
		resolved = modelFromRuntime(drv, r.opts.DefaultModel, r.baseCfg)
	}
	r.mu.Lock()
	e.drv = drv
	e.err = err
	e.loadingDone()
	if err != nil {
		delete(r.entries, id)
	} else if e.model == "" {
		e.model = resolved
	}
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	r.createdTotal.Add(1)
	if r.onLifecycle != nil {
		r.onLifecycle()
	}
	return e, nil
}

func (e *sessEntry) loadingDone() {
	if e.loading != nil {
		close(e.loading)
		e.loading = nil
	}
}

func (r *SessionRegistry) openDriver(ctx context.Context, e *sessEntry) (wfrun.TurnDriver, error) {
	model := e.model
	if model == "" {
		model = r.opts.DefaultModel
	}
	req := wfcliHeadless(e.id, model, e.cwd)
	bctx := ctx
	if e.cwd != "" {
		bctx = wfcore.WithScopeValue(bctx, wfcore.ScopeWorkspace, e.cwd)
	}
	cfgPath := r.baseCfg
	if cfgPath == "" {
		cfgPath = resolveConfigPath(r.opts.ConfigPath)
	}
	if cfgPath != "" {
		bctx = wfcore.WithScopeValue(bctx, wfcore.ScopeConfigPath, cfgPath)
	}
	if r.sessionDir != "" {
		bctx = wfcore.WithScopeValue(bctx, wfcore.ScopeSessionDir, r.sessionDir)
	}
	// Server sessions persist via independent run contexts: use context.WithoutCancel
	// so cancelling one caller's prompt context does not destroy the session runtime.
	var seams wfrun.SessionSeams
	if r.seams != nil {
		seams = r.seams(e.id)
	}
	drv, err := wfrun.OpenSessionRuntime(context.WithoutCancel(bctx), req, seams)
	if err != nil {
		return nil, RPCError(-32603, wfcoreCodeString(err), "session.open", err.Error())
	}
	return drv, nil
}

// Close shuts down a resident session runtime (idempotent, even if unknown).
func (r *SessionRegistry) Close(ctx context.Context, id string) error {
	r.mu.Lock()
	_, ok := r.entries[id]
	r.closed[id] = true
	r.mu.Unlock()
	if ok {
		if drv, found := r.Driver(id); found && drv != nil {
			_ = drv.Close()
		}
		r.mu.Lock()
		delete(r.entries, id)
		r.mu.Unlock()
	}
	if r.onLifecycle != nil {
		r.onLifecycle()
	}
	return nil
}

// Resume loads or attaches the runtime without replaying history.
func (r *SessionRegistry) Resume(ctx context.Context, id, cwd string) error {
	if id == "" {
		return RPCError(-32602, "WF4100", "session.resume", "sessionId is required")
	}
	r.mu.Lock()
	delete(r.closed, id)
	r.mu.Unlock()
	c := cwd
	if c == "" {
		c = r.cwdForSession(id)
	}
	_, err := r.ensureRuntime(context.WithoutCancel(ctx), id, c, "", "", false)
	return err
}

func (r *SessionRegistry) cwdForSession(id string) string {
	r.mu.Lock()
	if e, ok := r.entries[id]; ok && e.cwd != "" {
		c := e.cwd
		r.mu.Unlock()
		return c
	}
	r.mu.Unlock()
	cwd, _, _, _ := r.ReadDiskInfo(id)
	return cwd
}

// Delete refuses active sessions and requires explicit confirm=true (0813).
func (r *SessionRegistry) Delete(ctx context.Context, id string, confirm bool, isBusy func(string) bool) error {
	if !confirm {
		return RPCError(-32602, "WF8102", "session.delete", "confirm=true is required")
	}
	if isBusy != nil && isBusy(id) {
		return RPCError(-32000, "WF7105", "session.delete", "cannot delete a working or needs_input session")
	}
	_ = r.Close(ctx, id)
	for _, suffix := range []string{".db", ".db-wal", ".db-shm"} {
		err := os.Remove(filepath.Join(r.sessionDir, id+suffix))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if r.opts.Store != nil {
		_ = r.opts.Store.Remove(id)
	}
	return nil
}

func (r *SessionRegistry) ActiveCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.entries {
		if e.drv != nil {
			n++
		}
	}
	return n
}

// CreatedTotal counts runtime constructions (singleflight invariant evidence).
func (r *SessionRegistry) CreatedTotal() int { return int(r.createdTotal.Load()) }

func (r *SessionRegistry) ResidentIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := []string{}
	for id, e := range r.entries {
		if e.drv != nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (r *SessionRegistry) Meta(id string) (string, string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[id]; ok {
		return e.cwd, e.title, e.model
	}
	return "", "", ""
}

func (r *SessionRegistry) SetTitle(id, title string) {
	r.mu.Lock()
	if e, ok := r.entries[id]; ok {
		e.title = title
	}
	r.mu.Unlock()
}

func (r *SessionRegistry) SetModel(id, model string) {
	r.mu.Lock()
	if e, ok := r.entries[id]; ok {
		e.model = model
	}
	r.mu.Unlock()
}

func (r *SessionRegistry) TouchIfIdle(id string, now int64) {
	r.mu.Lock()
	if e, ok := r.entries[id]; ok {
		e.lastTouch.Store(now)
	}
	r.mu.Unlock()
}

func (r *SessionRegistry) SetTerminal(id, kind string) {
	r.terminalMu().Lock()
	r.terminal[id] = kind
	r.terminalMu().Unlock()
}

var termMu sync.Mutex

func (r *SessionRegistry) terminalMu() *sync.Mutex { return &termMu }

func (r *SessionRegistry) TerminalOf(id string) string {
	termMu.Lock()
	defer termMu.Unlock()
	return r.terminal[id]
}

// ReadDiskInfo reads (cwd, title, model, entries) from a session DB on disk
// without leaving detached handles open.
func (r *SessionRegistry) ReadDiskInfo(id string) (cwd, title, model string, entries []wfdurable.Entry) {
	mgr, err := wfdurable.OpenManager(r.sessionDir)
	if err != nil {
		return "", "", "", nil
	}
	defer mgr.Close()
	s, err := mgr.OpenDetached(id)
	if err != nil || s == nil {
		return "", "", "", nil
	}
	defer func() { _ = s.Close() }()
	a := s.Agent(wfdurable.RootConversationID)
	entries = s.Entries(wfdurable.RootConversationID)
	if st, err := wfcontrol.StoredState(s, wfdurable.RootConversationID); err == nil {
		title = strings.TrimSpace(st.Title)
		model = strings.TrimSpace(st.Model)
	}
	if model == "" || title == "" {
		if st, err := wfcontrol.ReplayState(s, wfdurable.RootConversationID); err == nil {
			if title == "" {
				title = strings.TrimSpace(st.Title)
			}
			if model == "" {
				model = strings.TrimSpace(st.Model)
			}
		}
	}
	if model == "" {
		model = strings.TrimSpace(a.Model)
	}
	return a.Cwd, title, model, entries
}

func controlSessionOf(drv wfrun.TurnDriver) *wfdurable.Session {
	cx := &wfcontrol.ControlCtx{}
	drv.BindControlSeams(cx)
	return cx.Session
}

// replayOutputCap bounds one replayed tool result to 32 KiB (issue 0834 D3).
const replayOutputCap = 32 << 10

// boundedTail keeps the last limit bytes of s, aligned to a UTF-8 rune start.
func boundedTail(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	const marker = "…"
	tail := s[len(s)-(limit-len(marker)):]
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return marker + tail
}

type replayToolCall struct {
	name string
	args json.RawMessage
}

// buildReplayUpdates converts durable entries to ACP session/update params.
func buildReplayUpdates(s *wfdurable.Session, sessionID, cwd string) []map[string]any {
	if cwd == "" {
		cwd = s.Agent(wfdurable.RootConversationID).Cwd
	}
	entries := s.Entries(wfdurable.RootConversationID)
	callsByID := map[string]replayToolCall{}
	var out []map[string]any
	for _, e := range entries {
		if e.Kind == wfdurable.KindReset {
			clear(callsByID)
			continue
		}
		for _, m := range e.Model {
			switch v := m.(type) {
			case message.ItemUser:
				// Harness-injected user messages (runtime context, system
				// reminders, hook metadata) are not user turns: never project
				// them as user_message_chunk on replay (0848).
				if message.IsSyntheticUser(v) || wfdurable.IsRuntimeContext(v) {
					continue
				}
				for _, c := range v.Content {
					if c.Text != "" {
						out = append(out, map[string]any{
							"sessionId": sessionID,
							"update": map[string]any{
								"sessionUpdate": "user_message_chunk",
								"content":       map[string]any{"type": "text", "text": c.Text},
							},
						})
					}
				}
				// Persisted image references travel as metadata-only image chunks
				// (0207 AC-207-06): never dump att.Bytes into replay notifications.
				for _, att := range v.Attachments {
					uri := ""
					if att.OriginalPath != "" {
						uri = filepath.Base(att.OriginalPath)
					}
					out = append(out, userImageUpdate(sessionID,
						imageContentBlock(att.Mime, uri, att.Sha256, att.Width, att.Height)))
				}
			case message.ItemAssistant:
				out = append(out, replayAssistantUpdates(sessionID, v.Content)...)
			case message.ItemToolCall:
				callsByID[string(v.ID)] = replayToolCall{
					name: v.Name,
					args: json.RawMessage(v.Arguments),
				}
				upd := map[string]any{
					"sessionUpdate": "tool_call", "toolCallId": v.ID,
					"title": ToolCallTitle(v.Name, v.Arguments),
					"kind":  MapACPToolKind(v.Name), "status": "in_progress",
				}
				if len(v.Arguments) > 0 && string(v.Arguments) != "null" {
					upd["rawInput"] = v.Arguments
				}
				out = append(out, map[string]any{"sessionId": sessionID, "update": upd})
			case message.ItemToolResult:
				st := "completed"
				if v.IsError {
					st = "failed"
				}
				var text strings.Builder
				for _, c := range v.Content {
					if c.Text != "" {
						text.WriteString(c.Text)
					}
				}
				upd := map[string]any{
					"sessionUpdate": "tool_call_update", "toolCallId": v.ID, "status": st,
				}
				if outText := boundedTail(text.String(), replayOutputCap); outText != "" {
					upd["content"] = toolOutputContent(outText)
				}
				if call, ok := callsByID[string(v.ID)]; ok {
					prependToolDiffContent(upd, call.name, call.args, cwd)
				}
				out = append(out, map[string]any{"sessionId": sessionID, "update": upd})
			}
		}
	}
	return out
}

// replayAssistantUpdates projects one stored assistant message. Thinking and
// reasoning blocks are emitted before text so replay matches live streaming
// order even when a provider stored Content as [text, thinking]. Relative
// order within thinking blocks and within text blocks is preserved.
func replayAssistantUpdates(sessionID string, blocks []message.AssistantBlock) []map[string]any {
	var thinking, rest []message.AssistantBlock
	for _, b := range blocks {
		if b.Text == "" {
			continue
		}
		if b.Type == "reasoning" || b.Type == "thinking" {
			thinking = append(thinking, b)
			continue
		}
		rest = append(rest, b)
	}
	out := make([]map[string]any, 0, len(thinking)+len(rest))
	for _, b := range thinking {
		out = append(out, assistantReplayUpdate(sessionID, "agent_thought_chunk", b.Text))
	}
	for _, b := range rest {
		out = append(out, assistantReplayUpdate(sessionID, "agent_message_chunk", b.Text))
	}
	return out
}

func assistantReplayUpdate(sessionID, update, text string) map[string]any {
	return map[string]any{
		"sessionId": sessionID,
		"update": map[string]any{
			"sessionUpdate": update,
			"content":       map[string]any{"type": "text", "text": text},
		},
	}
}

func isValidSessionID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for i, c := range id {
		if i == 0 {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
				return false
			}
			continue
		}
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func nowMillis() int64 {
	return time.Now().UnixMilli()
}

func wfcoreCodeString(err error) string {
	if c := string(wfcore.CodeOf(err)); c != "" {
		return c
	}
	return "WF9001"
}

func marshalJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
