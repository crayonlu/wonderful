package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/roster"
	"github.com/crayonlu/wonderful/server/transport"
)

func (s *Server) rpcSessionNew(c *transport.Conn, raw json.RawMessage) (any, *proto.Error) {
	var p struct {
		Cwd   string         `json:"cwd"`
		Meta  map[string]any `json:"_meta"`
		Model string         `json:"model"`
	}
	_ = json.Unmarshal(raw, &p)
	id, err := s.reg.New(context.WithoutCancel(c.Context()), p.Cwd, p.Meta, p.Model)
	if err != nil {
		return nil, asRPCError(err)
	}
	s.storeTouch([]string{id})
	s.attachClient(c, id, false)
	s.recomputeRoster()
	return map[string]any{"sessionId": id}, nil
}

func (s *Server) rpcSessionLoad(c *transport.Conn, raw json.RawMessage, replay bool) (any, *proto.Error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
	}
	_ = json.Unmarshal(raw, &p)
	method := "session/resume"
	if replay {
		method = "session/load"
	}
	if p.SessionID == "" {
		return nil, RPCError(-32602, "WF8102", method, "sessionId is required")
	}
	if s.isSubagentID(p.SessionID) {
		return nil, RPCError(proto.CodeMethodNotFound, "WF8101", method, "subagent child sessions do not support "+method)
	}
	ctx := context.WithoutCancel(c.Context())
	cwd := p.Cwd
	if cwd == "" {
		cwd = s.reg.cwdForSession(p.SessionID)
	}
	if _, err := s.reg.ensureRuntime(ctx, p.SessionID, cwd, "", "", false); err != nil {
		return nil, asRPCError(err)
	}
	s.setSessionArchived(p.SessionID, false)
	s.storeTouch([]string{p.SessionID})
	lastHubSeq := s.hub.LastSeq(p.SessionID)

	if replay {
		// Subscribe with capture ON so live events published during replay are
		// buffered and only released after all replay frames hit the socket.
		s.attachClientCapturing(c, p.SessionID)
		// Send subagent announcements FIRST (so late-attaching clients learn
		// parent ownership before any child event).
		s.backfillSubagentsForParent(c, p.SessionID)
		// Replay durable history synchronously to this connection ONLY.
		drv, _ := s.reg.Driver(p.SessionID)
		sess := controlSessionOf(drv)
		var paramsList []map[string]any
		if sess != nil {
			paramsList = buildReplayUpdates(sess, p.SessionID, s.reg.cwdForSession(p.SessionID))
		}
		for _, params := range paramsList {
			_ = c.Notify("session/update", withReplayMeta(params))
		}
		lastHubSeq = s.hub.LastSeq(p.SessionID)
		s.releaseClientCapture(c, p.SessionID)
	} else {
		// resume: live attach WITHOUT any history replay.
		s.attachClient(c, p.SessionID, false)
		s.sendOpenInteractions(c, p.SessionID)
		s.backfillSubagentsForParent(c, p.SessionID)
	}
	s.recomputeRoster()
	return map[string]any{"sessionId": p.SessionID, "lastSeq": lastHubSeq}, nil
}

func withReplayMeta(params map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range params {
		if k != "_meta" {
			out[k] = v
		}
	}
	meta := map[string]any{"com.wonderful/isReplay": true}
	if orig, ok := params["_meta"].(map[string]any); ok {
		for k, v := range orig {
			meta[k] = v
		}
	}
	out["_meta"] = meta
	return out
}

// attachClient attaches (or reuses) a live-only subscription for client c.
func (s *Server) attachClient(c *transport.Conn, sessionID string, _ bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byC := s.att[sessionID]
	if byC == nil {
		byC = map[uint64]*clientAttachment{}
		s.att[sessionID] = byC
	}
	if ca, ok := byC[c.ID]; ok {
		if !ca.started {
			s.startPump(c, sessionID, ca)
		}
		return
	}
	sub := s.hub.Subscribe(sessionID, c.ID)
	ca := &clientAttachment{conn: c, sub: sub}
	byC[c.ID] = ca
	s.startPump(c, sessionID, ca)
}

func (s *Server) attachClientCapturing(c *transport.Conn, sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byC := s.att[sessionID]
	if byC == nil {
		byC = map[uint64]*clientAttachment{}
		s.att[sessionID] = byC
	}
	if ca, ok := byC[c.ID]; ok {
		ca.sub.Unsubscribe()
		if ca.cancel != nil {
			ca.cancel()
		}
	}
	sub := s.hub.SubscribeCapture(sessionID, c.ID)
	byC[c.ID] = &clientAttachment{conn: c, sub: sub}
}

func (s *Server) releaseClientCapture(c *transport.Conn, sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byC := s.att[sessionID]
	ca, ok := byC[c.ID]
	if !ok {
		return
	}
	s.hub.ReleaseCapture(ca.sub)
	s.startPump(c, sessionID, ca)
}

func (s *Server) startPump(c *transport.Conn, sessionID string, ca *clientAttachment) {
	if ca.started {
		return
	}
	ca.started = true
	ctx, cancel := context.WithCancel(c.Context())
	ca.cancel = cancel
	s.activePumps.Add(1)
	go func() {
		defer s.activePumps.Add(-1)
		defer ca.sub.Unsubscribe()
		for {
			env, err := ca.sub.Recv(ctx)
			if err != nil {
				return
			}
			if env.Type == "subagent_update" {
				if !c.SubagentsSupported() {
					continue
				}
				_ = c.Notify("session/update", map[string]any{
					"sessionId": env.SessionID, "update": env.Payload,
				})
				continue
			}
			if upd := sessionUpdateFromEnvelope(env); upd != nil {
				s.enrichProjectedSessionUpdate(ctx, sessionID, upd, true)
				if ctx.Err() != nil {
					return
				}
				_ = c.Notify("session/update", upd)
			}
		}
	}()
}

// promptBlock is one ACP session/prompt content block. Data is deliberately
// not decoded: base64 image bytes must never be copied into session/update
// notifications (0207 AC-207-06).
type promptBlock struct {
	Type     string         `json:"type"`
	Text     string         `json:"text"`
	MimeType string         `json:"mimeType"`
	URI      string         `json:"uri"`
	Name     string         `json:"name"`
	Data     string         `json:"data"`
	Meta     map[string]any `json:"_meta"`
}

func (s *Server) handlePrompt(c *transport.Conn, m proto.Message) {
	var p struct {
		SessionID string        `json:"sessionId"`
		Prompt    []promptBlock `json:"prompt"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil || p.SessionID == "" {
		_ = c.Respond(m.ID, nil, RPCError(-32602, "WF8102", "session/prompt", "sessionId and prompt required"))
		return
	}
	if s.isSubagentID(p.SessionID) {
		_ = c.Respond(m.ID, nil, RPCError(proto.CodeMethodNotFound, "WF8101", "session/prompt", "subagent sessions cannot receive session/prompt"))
		return
	}
	drv, ok := s.reg.Driver(p.SessionID)
	if !ok {
		// Allow prompting an existing disk session directly.
		if err := s.reg.Resume(context.Background(), p.SessionID, ""); err != nil {
			_ = c.Respond(m.ID, nil, asRPCError(err))
			return
		}
		drv, ok = s.reg.Driver(p.SessionID)
		if !ok {
			_ = c.Respond(m.ID, nil, RPCError(-32602, "WF8102", "session/prompt", "unknown session"))
			return
		}
	}
	text := ""
	for i, b := range p.Prompt {
		if b.Type == "text" || b.Type == "" {
			if i > 0 {
				text += "\n"
			}
			text += b.Text
		}
	}
	s.lastActiveNow()
	// 0844: auto-name untitled sessions from the first prompt so the dashboard
	// shows a readable title instead of an opaque s-<timestamp> id.
	if strings.TrimSpace(text) != "" {
		_, title, _ := s.reg.Meta(p.SessionID)
		if title == "" && !s.hasTitleOverride(p.SessionID) {
			if auto := autoTitle(text); auto != "" {
				s.reg.SetTitle(p.SessionID, auto)
				if s.opts.Store != nil {
					_ = s.opts.Store.SetTitleOverride(p.SessionID, auto)
				}
			}
		}
	}
	// Prompting a previously archived session brings it back onto Dashboard.
	s.setSessionArchived(p.SessionID, false)
	// 0844: clear any prior terminal failure at the start of a new turn so a
	// single error never poisons the session's activity forever.
	s.reg.SetTerminal(p.SessionID, "")
	s.recomputeRoster()
	// Publish live image metadata before the turn starts so attached clients
	// render the attachment placeholder immediately (0207 AC-207-06).
	for _, b := range p.Prompt {
		if b.Type == "image" {
			s.publishPromptImage(p.SessionID, b)
		}
	}
	// Turn runs independently of client connection lifetime: disconnecting the
	// client never cancels the turn (issue 0813 invariant).
	turnCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if cwd := s.reg.cwdForSession(p.SessionID); cwd != "" {
		turnCtx = wfcore.WithScopeValue(turnCtx, wfcore.ScopeWorkspace, cwd)
	}
	attachPaths, cleanup := collectPromptImagePaths(p.Prompt, s.reg.cwdForSession(p.SessionID))
	defer cleanup()
	sink := sessionSink{srv: s, sessionID: p.SessionID}
	resp, err := func() (wfcli.HeadlessResponse, error) {
		if len(attachPaths) > 0 {
			if ad, ok := drv.(interface {
				SubmitPromptWithAttachments(context.Context, string, []string, wfcore.EventSink) (wfcli.HeadlessResponse, error)
			}); ok {
				return ad.SubmitPromptWithAttachments(turnCtx, text, attachPaths, sink)
			}
		}
		return drv.SubmitPrompt(turnCtx, text, sink)
	}()
	s.recomputeRoster()
	if err != nil {
		if isTurnInterrupted(resp.Exit, err) {
			s.recomputeRoster()
			_ = c.Respond(m.ID, map[string]any{"stopReason": "cancelled", "usage": resp.Usage}, nil)
			return
		}
		s.reg.SetTerminal(p.SessionID, "failed")
		s.recomputeRoster()
		_ = c.Respond(m.ID, nil, asRPCError(err))
		return
	}
	stop := map[wfcore.ExitKind]string{
		wfcore.ExitStop: "end_turn", wfcore.ExitTruncated: "max_tokens",
		wfcore.ExitMaxTurns: "max_turn_requests", wfcore.ExitInterrupted: "cancelled",
		wfcore.ExitPausedByGuard: "refusal", wfcore.ExitBudgetExceeded: "max_tokens",
	}[resp.Exit]
	if stop == "" {
		stop = "end_turn"
	}
	_ = c.Respond(m.ID, map[string]any{"stopReason": stop, "usage": resp.Usage}, nil)
}

// autoTitle collapses whitespace in the first user prompt into a single clean
// one-line title of at most 48 runes, cutting cleanly at a word boundary with
// an ellipsis when truncated.
func autoTitle(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	r := []rune(strings.Join(fields, " "))
	if len(r) > 48 {
		cut := 47
		for i := cut; i > 24; i-- {
			if r[i] == ' ' {
				cut = i
				break
			}
		}
		return strings.TrimSpace(string(r[:cut])) + "…"
	}
	return strings.TrimSpace(string(r))
}

func (s *Server) hasTitleOverride(sessionID string) bool {
	if s.opts.Store == nil {
		return false
	}
	snap, err := s.opts.Store.Snapshot()
	if err != nil {
		return false
	}
	for _, m := range snap.Members {
		if m.SessionID == sessionID && m.TitleOverride != "" {
			return true
		}
	}
	return false
}

func isTurnInterrupted(exit wfcore.ExitKind, err error) bool {
	if exit == wfcore.ExitInterrupted || errors.Is(err, context.Canceled) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "interrupted") || strings.Contains(msg, "canceled") || strings.Contains(msg, "cancelled")
}

type sessionSink struct {
	srv       *Server
	sessionID string
}

// publishPromptImage emits a live user_message_chunk carrying only the image
// block's metadata. The raw base64 data field of the ACP prompt is ignored.
func (s *Server) publishPromptImage(sessionID string, b promptBlock) {
	uri := firstNonEmpty(b.URI, b.Name)
	shaHex := ""
	var width, height uint32
	if b.Meta != nil {
		shaHex, _ = b.Meta["com.wonderful/sha256"].(string)
		if v, ok := b.Meta["com.wonderful/width"].(float64); ok && v > 0 {
			width = uint32(v)
		}
		if v, ok := b.Meta["com.wonderful/height"].(float64); ok && v > 0 {
			height = uint32(v)
		}
	}
	content := imageContentBlock(b.MimeType, uri, shaHex, width, height)
	payload, err := json.Marshal(map[string]any{"type": "user_image_chunk", "content": content})
	if err != nil {
		return
	}
	s.hub.Publish(sessionID, "user_image_chunk", 0, payload, false)
}

func (sk sessionSink) OnAgent(ctx context.Context, ev wfcore.AgentEvent) error {
	sk.srv.hub.PublishAgent(sk.sessionID, ev)
	sk.srv.publishDiffContent(sk.sessionID, ev)
	return nil
}

func (s *Server) CancelSession(sessionID string) error {
	if s.isSubagentID(sessionID) {
		s.markSubagentCancelled(sessionID)
		return nil
	}
	s.cancelSessionInteractions(sessionID)
	if drv, ok := s.reg.Driver(sessionID); ok {
		if err := drv.Interrupt(context.Background()); err != nil {
			s.recomputeRoster()
			return err
		}
	}
	s.recomputeRoster()
	return nil
}

func (s *Server) cancelSessionInteractions(sessionID string) {
	s.interactions.CancelSession(sessionID)
}

func (s *Server) rpcSteer(method string, raw json.RawMessage) (any, *proto.Error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
	}
	_ = json.Unmarshal(raw, &p)
	drv, ok := s.reg.Driver(p.SessionID)
	if !ok {
		return nil, RPCError(-32602, "WF8102", method, "session is not loaded")
	}
	var err error
	if method == "_com.wonderful/session/steer" {
		err = drv.Steer(context.Background(), p.Text)
	} else {
		err = drv.FollowUp(context.Background(), p.Text)
	}
	if err != nil {
		return nil, asRPCError(err)
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) rpcResolveInteraction(raw json.RawMessage) (any, *proto.Error) {
	var p struct {
		SessionID string `json:"sessionId"`
		ID        string `json:"interactionId"`
	}
	_ = json.Unmarshal(raw, &p)
	if p.SessionID == "" || p.ID == "" {
		return nil, RPCError(-32602, "WF8102", "_com.wonderful/interaction/resolve", "sessionId and interactionId required")
	}
	res, perr := s.resolveClientInteraction(p.SessionID, p.ID, raw)
	if perr != nil {
		return nil, &proto.Error{Code: perr.code, Message: perr.msg, Data: proto.ErrorData{Code: perr.wf}}
	}
	s.recomputeRoster()
	return res, nil
}

func (s *Server) recomputeRoster() {
	now := time.Now().UnixMilli()
	var pinnedSet = map[string]bool{}
	var archivedSet = map[string]bool{}
	var pinRank map[string]int64 = map[string]int64{}
	titleOv := map[string]string{}
	var seenIDs []string
	if s.opts.Store != nil {
		if snap, err := s.opts.Store.Snapshot(); err == nil {
			for i, m := range snap.Members {
				pinnedSet[m.SessionID] = m.Pinned
				pinRank[m.SessionID] = int64(i)
				if m.Archived {
					archivedSet[m.SessionID] = true
				}
				if m.TitleOverride != "" {
					titleOv[m.SessionID] = m.TitleOverride
				}
			}
		}
	}

	resident := map[string]roster.RosterEntry{}
	for _, id := range s.reg.ResidentIDs() {
		cwd, title, model := s.reg.Meta(id)
		if ov, ok := titleOv[id]; ok {
			title = ov
		}
		drv, _ := s.reg.Driver(id)
		pending := len(s.interactions.OpenForSession(id))
		state := ""
		jobs := 0
		lastSummary := ""
		contextPercent := 0
		if drv != nil {
			state = string(drv.State())
			if wi, ok := drv.(interface{ ActiveJobs() int }); ok {
				jobs = wi.ActiveJobs()
			}
			if ls, ok := drv.(interface{ LastAssistantSummary() string }); ok {
				lastSummary = ls.LastAssistantSummary()
			}
			contextPercent = contextPercentOf(drv)
		}
		act := roster.DeriveActivity(pending, state, jobs, true, roster.Activity(s.reg.TerminalOf(id)))
		if act == roster.ActIdle {
			s.reg.TouchIfIdle(id, now)
		}
		resident[id] = roster.RosterEntry{
			SessionID: id, Title: title, Cwd: cwd, ModelID: model, Activity: act,
			LastTurnSummary: lastSummary, Resident: true, LastChangeUnixMS: s.rosterChangeTime(id, fmt.Sprintf("%s|%s|%s|%s|%d", act, lastSummary, title, model, contextPercent), now),
			Pinned: pinnedSet[id], Origin: "local", Archived: archivedSet[id],
			ContextPercent: contextPercent, GitBranch: roster.ReadGitBranch(cwd),
		}
		seenIDs = append(seenIDs, id)
	}

	// Disk sessions not resident -> inactive.
	var all []roster.RosterEntry
	for _, e := range resident {
		all = append(all, e)
	}
	mgr, err := wfdurable.OpenManager(s.reg.sessionDir)
	if err == nil {
		if ids, lerr := mgr.List(); lerr == nil {
			for _, id := range ids {
				if _, ok := resident[id]; ok {
					continue
				}
				cwd, title, model, _ := s.reg.ReadDiskInfo(id)
				if ov, ok := titleOv[id]; ok {
					title = ov
				}
				diskMS := now
				if fi, serr := os.Stat(filepath.Join(s.reg.sessionDir, id+".db")); serr == nil && fi.ModTime().UnixMilli() > 0 {
					diskMS = fi.ModTime().UnixMilli()
				}
				all = append(all, roster.RosterEntry{
					SessionID: id, Title: title, Cwd: cwd, ModelID: model, Activity: roster.ActInactive,
					Resident: false, LastChangeUnixMS: s.rosterChangeTime(id, fmt.Sprintf("disk|%s|%d", title, diskMS), diskMS), Pinned: pinnedSet[id], Origin: "local", Archived: archivedSet[id],
					GitBranch: roster.ReadGitBranch(cwd),
				})
			}
		}
		_ = mgr.Close()
	}
	sort.Strings(seenIDs)
	if len(seenIDs) > 0 {
		s.storeTouch(seenIDs)
	}
	s.roster.Replace(all)
}

func (s *Server) rosterChangeTime(id, sig string, now int64) int64 {
	s.rosterClockMu.Lock()
	defer s.rosterClockMu.Unlock()
	if s.rosterLastSig == nil {
		s.rosterLastSig = map[string]string{}
		s.rosterLastChange = map[string]int64{}
	}
	if prev, ok := s.rosterLastSig[id]; !ok || prev != sig {
		s.rosterLastSig[id] = sig
		s.rosterLastChange[id] = now
	}
	return s.rosterLastChange[id]
}

func contextPercentOf(drv wfrun.TurnDriver) int {
	cu, ok := drv.(wfrun.ContextUsageReader)
	if !ok {
		return 0
	}
	used, window := cu.ContextUsage()
	if used <= 0 || window <= 0 {
		return 0
	}
	if used >= window {
		return 100
	}
	pct := used * 100 / window
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (s *Server) sessionActivity(id string) roster.Activity {
	for _, e := range s.roster.Snapshot() {
		if e.SessionID == id {
			return e.Activity
		}
	}
	return roster.ActInactive
}

func (s *Server) sessionListResult() map[string]any {
	// Recompute so sessions persisted by a previous server incarnation appear
	// as inactive/dormant rows right after a restart (0818 AC-4).
	s.recomputeRoster()
	entries := s.roster.Snapshot()
	out := []map[string]any{}
	for _, e := range entries {
		m := map[string]any{"sessionId": e.SessionID, "title": e.Title, "cwd": e.Cwd}
		_ = m
		item := map[string]any{"sessionId": e.SessionID, "cwd": e.Cwd}
		if e.Archived {
			item["archived"] = true
		}
		if e.Title != "" {
			item["title"] = e.Title
		}
		out = append(out, item)
	}
	return map[string]any{"sessions": out}
}

func (s *Server) handleWorkspaceOp(method string, raw json.RawMessage) (any, *proto.Error) {
	if s.opts.Store == nil {
		return nil, RPCError(-32000, "WF8103", method, "workspace store is not enabled")
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Title     string `json:"title"`
		Pinned    bool   `json:"pinned"`
		Grouping  string `json:"grouping"`
		Archived  bool   `json:"archived"`
	}
	_ = json.Unmarshal(raw, &p)
	var err error
	switch method {
	case "_com.wonderful/workspace/pin", "_com.wonderful/dashboard/pin":
		err = s.opts.Store.SetPinned(p.SessionID, p.Pinned)
	case "_com.wonderful/workspace/title":
		err = s.opts.Store.SetTitleOverride(p.SessionID, p.Title)
	case "_com.wonderful/workspace/grouping":
		err = s.opts.Store.SetGrouping(p.Grouping)
	case "_com.wonderful/workspace/archive":
		err = s.storeSetArchived(p.SessionID, p.Archived)
	}
	if err != nil {
		return nil, asRPCError(err)
	}
	s.recomputeRoster()
	return map[string]any{"ok": true}, nil
}

func (s *Server) storeSetArchived(sessionID string, archived bool) error {
	if strings.TrimSpace(sessionID) == "" {
		return RPCError(-32602, "WF8102", "_com.wonderful/workspace/archive", "sessionId is required")
	}
	return s.opts.Store.SetArchived(sessionID, archived)
}

// setSessionArchived flips a session's archive flag only when it differs from
// the persisted value, avoiding redundant SQLite writes on every prompt.
func (s *Server) setSessionArchived(sessionID string, archived bool) {
	if s.opts.Store == nil || sessionID == "" {
		return
	}
	snap, err := s.opts.Store.Snapshot()
	if err != nil {
		return
	}
	current := false
	for _, m := range snap.Members {
		if m.SessionID == sessionID {
			current = m.Archived
			break
		}
	}
	if current != archived {
		if err := s.storeSetArchived(sessionID, archived); err == nil {
			s.recomputeRoster()
		}
	}
}

func (s *Server) lastActiveNow() {
	s.mu.Lock()
	s.lastActive = time.Now()
	s.mu.Unlock()
}

// wfcliHeadless builds the base request for a server-owned session runtime.
func wfcliHeadless(sessionID, model, cwd string) wfcli.HeadlessRequest {
	return wfcli.HeadlessRequest{SessionID: sessionID, Model: model, Prompt: "", MaxTurns: 25, Retries: 4}
}
