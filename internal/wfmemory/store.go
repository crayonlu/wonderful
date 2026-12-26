package wfmemory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Store is the memory.markdown-fts implementation. It is goroutine-safe.
type Store struct {
	cfg      Config
	idx      *index
	mu       sync.Mutex
	redact   func(string) string
	embedder Embedder
}

// SetRedactor installs the secret redactor applied to model-originated memory
// proposals before they touch disk (issue 0203 proposal redaction tail). Human
// writes through Remember stay verbatim: the user asked for that exact text.
func (s *Store) SetRedactor(f func(string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.redact = f
}

// Open creates the layout and index.
func Open(cfg Config) (*Store, error) {
	cfg = cfg.withDefaults()
	if cfg.Root == "" {
		return nil, &wfcore.WFError{Code: wfcore.WF4302, Op: "no_root", Msg: "memory root is not configured"}
	}
	if err := os.MkdirAll(cfg.Root, 0o700); err != nil {
		return nil, err
	}
	db, err := openIndex(filepath.Join(cfg.Root, "index.sqlite"))
	if err != nil {
		return nil, err
	}
	s := &Store{cfg: cfg, idx: &index{db: db}}
	if err := s.ensureScopeDirs(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.initVector(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the index.
func (s *Store) Close() error { return s.idx.db.Close() }

// Config exposes the effective configuration.
func (s *Store) Config() Config { return s.cfg }

func (s *Store) ensureScopeDirs() error {
	for _, sc := range []Scope{ScopeUser, ScopeProject} {
		dir, err := s.scopeDir(sc)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(dir, "topics"), 0o700); err != nil {
			return err
		}
	}
	if s.cfg.SessionID != "" {
		dir, err := s.scopeDir(ScopeSession)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(dir, "topics"), 0o700); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) scopeDir(scope Scope) (string, error) {
	if !scope.valid() {
		return "", invalidScope(scope)
	}
	switch scope {
	case ScopeUser:
		return filepath.Join(s.cfg.Root, "user"), nil
	case ScopeProject:
		return s.cfg.ProjectDir, nil
	default:
		if s.cfg.SessionID == "" {
			return "", &wfcore.WFError{Code: wfcore.WF4302, Op: "no_session", Msg: "session scope needs a session id"}
		}
		return filepath.Join(s.cfg.Root, "session", s.cfg.SessionID), nil
	}
}

func (s *Store) indexSession(scope Scope) string {
	if scope == ScopeSession {
		return s.cfg.SessionID
	}
	return ""
}

// View returns a file from a scope, optionally a line range (1-based, inclusive).
func (s *Store) View(_ context.Context, scope Scope, rel string, lines *LineRange) (string, error) {
	dir, err := s.scopeDir(scope)
	if err != nil {
		return "", err
	}
	path, err := SafeJoin(dir, rel)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", &wfcore.WFError{Code: wfcore.WF4303, Op: "not_found", Msg: rel}
		}
		return "", err
	}
	if lines == nil {
		return string(b), nil
	}
	return sliceLines(string(b), lines.Start, lines.End), nil
}

// LineRange selects lines (1-based, inclusive).
type LineRange struct {
	Start int
	End   int
}

func sliceLines(content string, start, end int) string {
	if start < 1 {
		start = 1
	}
	lines := strings.Split(content, "\n")
	if start > len(lines) {
		return ""
	}
	if end <= 0 || end > len(lines) {
		end = len(lines)
	}
	return strings.Join(lines[start-1:end], "\n")
}

// Entrypoint renders MEMORY.md for prompt injection, truncated to the budget.
func (s *Store) Entrypoint(_ context.Context, scope Scope) (string, bool, error) {
	dir, err := s.scopeDir(scope)
	if err != nil {
		return "", false, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	out, truncated := truncateEntrypoint(activeIndexLines(string(b)), s.cfg.MaxLines, s.cfg.MaxBytes)
	return out, truncated, nil
}

// Entrypoints joins the truncated MEMORY.md of every scope for prompt
// injection. Empty scopes are skipped.
func (s *Store) Entrypoints(ctx context.Context) string {
	var parts []string
	for _, scope := range []Scope{ScopeUser, ScopeProject, ScopeSession} {
		text, _, err := s.Entrypoint(ctx, scope)
		if err != nil || strings.TrimSpace(text) == "" {
			continue
		}
		parts = append(parts, "### "+string(scope)+" memory\n\n"+text)
	}
	return strings.Join(parts, "\n\n")
}

// Propose records a model-originated change in the inbox. The truth is never
// touched here.
func (s *Store) Propose(ctx context.Context, p Proposal) (string, error) {
	if !p.Scope.valid() {
		return "", invalidScope(p.Scope)
	}
	if p.Action == "" {
		p.Action = ActionAdd
	}
	if !p.Action.valid() {
		return "", &wfcore.WFError{Code: wfcore.WF4302, Op: "invalid_action", Msg: string(p.Action)}
	}
	if p.Action != ActionDelete && strings.TrimSpace(p.Text) == "" {
		return "", &wfcore.WFError{Code: wfcore.WF4302, Op: "empty_text", Msg: "proposal text is empty"}
	}
	s.mu.Lock()
	rf := s.redact
	s.mu.Unlock()
	if rf != nil {
		p.Text = rf(p.Text)
		p.Reason = rf(p.Reason)
	}
	if p.Target != "" && !ValidSlug(p.Target) {
		return "", &wfcore.WFError{Code: wfcore.WF4302, Op: "invalid_name", Msg: "target must be a slug: " + p.Target}
	}
	if p.Scope == ScopeSession {
		p.SessionID = s.cfg.SessionID
	}
	p.ID = newProposalID()
	p.TS = time.Now().UTC()
	p.Status = StatusPending

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.AutoWrite {
		if _, err := s.rememberLocked(ctx, p.Scope, p.Text, ActorModel); err != nil {
			return "", err
		}
		p.Status = StatusAccepted
		p.DecidedTS = p.TS
	}
	inbox, err := s.readInboxLocked(p.Scope)
	if err != nil {
		return "", err
	}
	inbox = append(inbox, p)
	if err := s.writeInboxLocked(p.Scope, inbox); err != nil {
		return "", err
	}
	return p.ID, nil
}

// Remember writes directly to the truth (explicit user action).
func (s *Store) Remember(ctx context.Context, scope Scope, text string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rememberLocked(ctx, scope, text, ActorUser)
}

func (s *Store) rememberLocked(ctx context.Context, scope Scope, text string, actor Actor) (string, error) {
	if !scope.valid() {
		return "", invalidScope(scope)
	}
	if strings.TrimSpace(text) == "" {
		return "", &wfcore.WFError{Code: wfcore.WF4302, Op: "empty_text", Msg: "text is empty"}
	}
	dir, err := s.scopeDir(scope)
	if err != nil {
		return "", err
	}
	// Dedup: an identical normalized entry is not written twice.
	if existing, err := s.findByNormLocked(ctx, scope, text); err == nil && existing != "" {
		return existing, nil
	}
	title := titleOf(text, "note")
	slug, err := s.uniqueSlug(dir, slugify(title))
	if err != nil {
		return "", err
	}
	rel := filepath.Join("topics", slug+".md")
	topicPath, err := SafeJoin(dir, rel)
	if err != nil {
		return "", err
	}
	indexPath := filepath.Join(dir, "MEMORY.md")
	before := shaOf(indexPath)
	index, _ := os.ReadFile(indexPath)
	newIndex, topic := mergeAccepted(string(index), title, slug, text, ActionAdd, time.Now().UTC())
	if err := atomicWrite(topicPath, []byte(topic), 0o600); err != nil {
		return "", err
	}
	if err := atomicWrite(indexPath, []byte(newIndex+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := s.idx.appendEvent(ctx, Event{
		TS: time.Now().UTC(), Actor: actor, Op: ActionAdd, Path: rel,
		BeforeSHA: before, AfterSHA: shaOf(topicPath), SessionID: s.indexSession(scope),
	}); err != nil {
		return "", err
	}
	if err := s.reindexFilesLocked(ctx, scope, []string{"MEMORY.md", rel}); err != nil {
		return "", err
	}
	return rel, nil
}

func (s *Store) uniqueSlug(dir, base string) (string, error) {
	for i := 0; i < 100; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", base, i)
		}
		_, err := os.Stat(filepath.Join(dir, "topics", candidate+".md"))
		if os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", &wfcore.WFError{Code: wfcore.WF4302, Op: "slug_exhausted", Msg: base}
}

func (s *Store) findByNormLocked(ctx context.Context, scope Scope, text string) (string, error) {
	rows, err := s.idx.db.QueryContext(ctx,
		`SELECT path FROM entries WHERE scope=? AND session=? AND norm_sha=? LIMIT 1`,
		string(scope), s.indexSession(scope), normSHA(text))
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return "", err
		}
		return p, nil
	}
	return "", rows.Err()
}

// ListInbox returns proposals, oldest first.
func (s *Store) ListInbox(_ context.Context, scope *Scope) ([]Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var scopes []Scope
	if scope != nil {
		scopes = []Scope{*scope}
	} else {
		scopes = []Scope{ScopeUser, ScopeProject}
		if s.cfg.SessionID != "" {
			scopes = append(scopes, ScopeSession)
		}
	}
	var out []Proposal
	now := time.Now().UTC()
	for _, sc := range scopes {
		ps, err := s.readInboxLocked(sc)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			if p.Status == StatusPending && s.cfg.InboxTTLDays > 0 {
				if now.Sub(p.TS) > time.Duration(s.cfg.InboxTTLDays)*24*time.Hour {
					p.Expired = true
				}
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out, nil
}

// Search queries the FTS index; with the vector adapter enabled it also adds
// semantically close rows FTS could not match lexically (BF-0204-VECTOR).
func (s *Store) Search(ctx context.Context, q string, scope *Scope, limit int) ([]Hit, error) {
	if limit <= 0 {
		limit = 20
	}
	// Session rows are always filtered by this store's session, so an
	// unscoped search cannot see another session's memory.
	hits, err := s.idx.search(ctx, q, scope, s.cfg.SessionID, limit)
	if !s.vectorEnabled() {
		return hits, err
	}
	vecHits, verr := s.vectorSearch(ctx, q, scope, limit)
	if verr != nil || len(vecHits) == 0 {
		return hits, err
	}
	seen := map[string]bool{}
	for _, h := range hits {
		seen[hitKey(h)] = true
	}
	out := append([]Hit(nil), hits...)
	for _, h := range vecHits {
		if seen[hitKey(h)] {
			continue
		}
		seen[hitKey(h)] = true
		out = append(out, h)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, err
}

// Events returns the audit trail, newest first.
func (s *Store) Events(ctx context.Context, limit int) ([]Event, error) {
	return s.idx.events(ctx, limit)
}

// Reindex rebuilds the whole index from Markdown.
func (s *Store) Reindex(ctx context.Context) (ReindexReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := time.Now()
	if err := s.idx.clear(ctx); err != nil {
		return ReindexReport{}, err
	}
	report := ReindexReport{}
	for _, scope := range []Scope{ScopeUser, ScopeProject, ScopeSession} {
		dir, err := s.scopeDir(scope)
		if err != nil {
			continue
		}
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		files, entries, err := s.reindexScopeLocked(ctx, scope, dir)
		if err != nil {
			return report, err
		}
		report.Scopes = append(report.Scopes, scope)
		report.Files += files
		report.Entries += entries
	}
	report.Duration = time.Since(start)
	return report, nil
}

func (s *Store) reindexScopeLocked(ctx context.Context, scope Scope, dir string) (int, int, error) {
	files, entries := 0, 0
	var rels []string
	if _, err := os.Stat(filepath.Join(dir, "MEMORY.md")); err == nil {
		rels = append(rels, "MEMORY.md")
	}
	topics, err := filepath.Glob(filepath.Join(dir, "topics", "*.md"))
	if err == nil {
		for _, t := range topics {
			rel, err := filepath.Rel(dir, t)
			if err != nil {
				continue
			}
			rels = append(rels, rel)
		}
	}
	for _, rel := range rels {
		parsed, err := s.parseFile(dir, rel)
		if err != nil {
			continue
		}
		ids, err := s.idx.replaceFile(ctx, scope, s.indexSession(scope), filepath.ToSlash(rel), parsed)
		if err != nil {
			return files, entries, err
		}
		s.indexVectors(ctx, ids, parsed)
		files++
		entries += len(parsed)
	}
	return files, entries, nil
}

func (s *Store) reindexFilesLocked(ctx context.Context, scope Scope, rels []string) error {
	dir, err := s.scopeDir(scope)
	if err != nil {
		return err
	}
	for _, rel := range rels {
		parsed, err := s.parseFile(dir, rel)
		if err != nil {
			return err
		}
		ids, err := s.idx.replaceFile(ctx, scope, s.indexSession(scope), filepath.ToSlash(rel), parsed)
		if err != nil {
			return err
		}
		s.indexVectors(ctx, ids, parsed)
	}
	return nil
}

// parseFile turns a Markdown file into index entries.
func (s *Store) parseFile(dir, rel string) ([]Entry, error) {
	path, err := SafeJoin(dir, rel)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	content := string(b)
	if filepath.ToSlash(rel) == "MEMORY.md" {
		var out []Entry
		for i, raw := range strings.Split(content, "\n") {
			line := strings.TrimSpace(raw)
			// Struck lines (~~…~~ superseded/deleted) are an on-disk audit trail,
			// not live memory: never index them for model search.
			if line == "" || strings.HasPrefix(line, "~~") {
				continue
			}
			out = append(out, Entry{Path: filepath.ToSlash(rel), Line: i + 1, Body: line})
		}
		return out, nil
	}
	title := ""
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "# ") {
			title = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			break
		}
	}
	normText := content
	if i := strings.IndexByte(normText, '\n'); i >= 0 {
		normText = normText[i+1:]
	}
	return []Entry{{Path: filepath.ToSlash(rel), Line: 1, Title: title, Body: content,
		Norm: normSHA(strings.TrimSpace(normText))}}, nil
}

func newProposalID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("p-%d-%s", time.Now().UTC().UnixNano(), hex.EncodeToString(b[:]))
}

// activeIndexLines strips audit-only strikethrough lines before a MEMORY.md
// entrypoint is placed into a model prompt.
func activeIndexLines(content string) string {
	var keep []string
	for _, raw := range strings.Split(content, "\n") {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "~~") {
			continue
		}
		keep = append(keep, raw)
	}
	return strings.Join(keep, "\n")
}
