// Package wffs implements the file tools (issue 0302): locked, atomic read/write/edit.
package wffs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// MatchTier records how an edit matched.
type MatchTier int

const (
	MatchExact MatchTier = iota
	MatchCrlfLf
	MatchUnicode
	MatchTrailingWs
	MatchIndent
	MatchLineNumberPrefix
)

// Config controls the fs service.
type Config struct {
	MaxReadLines int
	MaxReadBytes int
	Freshness    bool
	PathLock     bool
}

func (c Config) withDefaults() Config {
	if c.MaxReadLines <= 0 {
		c.MaxReadLines = 2000
	}
	if c.MaxReadBytes <= 0 {
		c.MaxReadBytes = 51200
	}
	return c
}

// ReadReq / ReadOut.
type ReadReq struct {
	Path   string
	Offset int // 1-based
	Limit  int
}

type ReadOut struct {
	Content   string
	StartLine int
	EndLine   int
	Total     int
	More      bool
}

// WriteReq / WriteOut.
type WriteReq struct {
	Path    string
	Content []byte
}
type WriteOut struct {
	Bytes int
}

// Edit / EditReq / EditOut.
type Edit struct {
	OldText    string `json:"oldText"`
	NewText    string `json:"newText"`
	ReplaceAll bool   `json:"replaceAll"`
}

type EditReq struct {
	Path    string
	Edits   []Edit
	OldText string
	NewText string
}

type EditOut struct {
	Applied   int
	Tiers     []MatchTier
	LineDelta int64
}

type stamp struct {
	size  int64
	mtime int64
	sha   string
}

// Service is the in-process fs tool implementation.
type Service struct {
	root  string
	cfg   Config
	mu    sync.Mutex
	stamp map[string]stamp
	locks *lockTable
}

// New creates a service rooted at root (canonicalised).
func New(root string, cfg Config) (*Service, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	abs = norm.NFC.String(filepath.Clean(abs))
	return &Service{root: abs, cfg: cfg.withDefaults(), stamp: map[string]stamp{}, locks: newLockTable()}, nil
}

// Root returns the canonical workspace root.
func (s *Service) Root() string { return s.root }

// CanonicalKey resolves symlinks/.. and NFC-normalises a path, enforcing root.
func (s *Service) CanonicalKey(path string) (string, error) {
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.root, abs)
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	} else if resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(resolvedParent, filepath.Base(abs))
	}
	abs = norm.NFC.String(abs)
	if !within(s.root, abs) {
		return "", &wfcore.WFError{Code: wfcore.WF3202, Op: "path_outside_workspace",
			Msg: "path is outside workspace: " + path, Hint: "use a path under " + s.root}
	}
	return abs, nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type lockTable struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

func newLockTable() *lockTable { return &lockTable{m: map[string]*sync.Mutex{}} }

func (l *lockTable) lock(keys []string) func() {
	sort.Strings(keys)
	l.mu.Lock()
	ms := make([]*sync.Mutex, 0, len(keys))
	for _, k := range keys {
		m := l.m[k]
		if m == nil {
			m = &sync.Mutex{}
			l.m[k] = m
		}
		ms = append(ms, m)
	}
	l.mu.Unlock()
	for _, m := range ms {
		m.Lock()
	}
	return func() {
		for i := len(ms) - 1; i >= 0; i-- {
			ms[i].Unlock()
		}
	}
}

// Read returns line-numbered content. offset is 1-based.
func (s *Service) Read(_ context.Context, req ReadReq) (*ReadOut, error) {
	key, err := s.CanonicalKey(req.Path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(key)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, &wfcore.WFError{Code: wfcore.WF3207, Op: "file_not_found", Msg: "file not found: " + req.Path}
		}
		return nil, err
	}
	s.storeStamp(key, data)
	offset := req.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := req.Limit
	if limit <= 0 {
		limit = s.cfg.MaxReadLines
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	total := len(lines)
	if offset > total {
		return nil, &wfcore.WFError{Code: wfcore.WF3207, Op: "offset_out_of_range",
			Msg: fmt.Sprintf("offset %d is beyond end of file (%d lines)", offset, total)}
	}
	end := offset - 1 + limit
	if end > total {
		end = total
	}
	var b strings.Builder
	for i := offset - 1; i < end; i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		fmt.Fprintf(&b, "%6d→%s\n", i+1, line)
	}
	if end < total {
		fmt.Fprintf(&b, "\n(Showing lines %d-%d of %d. Use offset=%d to continue.)\n", offset, end, total, end+1)
	}
	return &ReadOut{Content: b.String(), StartLine: offset, EndLine: end, Total: total, More: end < total}, nil
}

// Write creates parent directories and writes atomically.
func (s *Service) Write(_ context.Context, req WriteReq) (*WriteOut, error) {
	key, err := s.CanonicalKey(req.Path)
	if err != nil {
		return nil, err
	}
	unlock := s.lockKeys(key)
	defer unlock()
	if err := s.checkFresh(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(key), 0o755); err != nil {
		return nil, err
	}
	if err := atomicWrite(key, req.Content); err != nil {
		return nil, err
	}
	s.storeStamp(key, req.Content)
	return &WriteOut{Bytes: len(req.Content)}, nil
}

// Edit applies edits atomically; any failure writes nothing.
func (s *Service) Edit(_ context.Context, req EditReq) (*EditOut, error) {
	key, err := s.CanonicalKey(req.Path)
	if err != nil {
		return nil, err
	}
	unlock := s.lockKeys(key)
	defer unlock()
	if err := s.checkFresh(key); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(key)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, &wfcore.WFError{Code: wfcore.WF3205, Op: "not_found_in_file", Msg: "file not found: " + req.Path}
		}
		return nil, err
	}
	edits := req.Edits
	if len(edits) == 0 && (req.OldText != "" || req.NewText != "") {
		edits = []Edit{{OldText: req.OldText, NewText: req.NewText}}
	}
	if len(edits) == 0 {
		return nil, &wfcore.WFError{Code: wfcore.WF3204, Op: "no_change", Msg: "no edits supplied"}
	}
	type span struct {
		start, end int
		newText    string
		tier       MatchTier
	}
	spans := make([]span, 0, len(edits))
	out := &EditOut{Tiers: []MatchTier{}}
	for _, e := range edits {
		if e.OldText == "" {
			return nil, &wfcore.WFError{Code: wfcore.WF3205, Op: "empty_old_text", Msg: "oldText must not be empty"}
		}
		if e.OldText == e.NewText {
			return nil, &wfcore.WFError{Code: wfcore.WF3204, Op: "no_change", Msg: "oldText equals newText"}
		}
		st, en, tier, n, err := findMatch(data, e.OldText)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, &wfcore.WFError{Code: wfcore.WF3205, Op: "not_found_in_file",
				Msg: "oldText not found in " + req.Path, Hint: "re-read the file and use the exact text"}
		}
		if n > 1 && !e.ReplaceAll {
			return nil, &wfcore.WFError{Code: wfcore.WF3201, Op: "ambiguous_match",
				Msg: fmt.Sprintf("oldText matched %d times; use replaceAll or a longer block", n)}
		}
		if n > 1 && tier != MatchExact && tier != MatchUnicode {
			return nil, &wfcore.WFError{Code: wfcore.WF3201, Op: "ambiguous_match",
				Msg: "fuzzy match is ambiguous; use exact text or replaceAll"}
		}
		if e.ReplaceAll {
			all := findAll(data, e.OldText)
			for _, sp := range all {
				spans = append(spans, span{sp[0], sp[1], e.NewText, tier})
			}
			out.Applied += len(all)
		} else {
			spans = append(spans, span{st, en, e.NewText, tier})
			out.Applied++
		}
		out.Tiers = append(out.Tiers, tier)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end {
			return nil, &wfcore.WFError{Code: wfcore.WF3206, Op: "overlapping_edits", Msg: "edits overlap"}
		}
	}
	next := append([]byte{}, data...)
	for i := len(spans) - 1; i >= 0; i-- {
		sp := spans[i]
		next = append(append(append([]byte{}, next[:sp.start]...), []byte(sp.newText)...), next[sp.end:]...)
	}
	if bytes.Equal(next, data) {
		return nil, &wfcore.WFError{Code: wfcore.WF3204, Op: "no_change", Msg: "edit produced no change"}
	}
	if err := atomicWrite(key, next); err != nil {
		return nil, err
	}
	s.storeStamp(key, next)
	out.LineDelta = int64(strings.Count(string(next), "\n") - strings.Count(string(data), "\n"))
	return out, nil
}

func (s *Service) lockKeys(keys ...string) func() {
	if !s.cfg.PathLock {
		return func() {}
	}
	return s.locks.lock(keys)
}

func (s *Service) storeStamp(key string, data []byte) {
	fi, err := os.Stat(key)
	if err != nil {
		return
	}
	h := sha256.Sum256(data)
	s.mu.Lock()
	s.stamp[key] = stamp{size: fi.Size(), mtime: fi.ModTime().UnixNano(), sha: hex.EncodeToString(h[:])}
	s.mu.Unlock()
}

func (s *Service) checkFresh(key string) error {
	if !s.cfg.Freshness {
		return nil
	}
	s.mu.Lock()
	old, ok := s.stamp[key]
	s.mu.Unlock()
	if !ok {
		return nil
	}
	data, err := os.ReadFile(key)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	h := sha256.Sum256(data)
	if hex.EncodeToString(h[:]) != old.sha {
		return &wfcore.WFError{Code: wfcore.WF3203, Op: "stale_file",
			Msg: "file changed since last read: " + key, Hint: "re-read the file before editing"}
	}
	return nil
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".wf-write-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// findMatch returns the first match and count at the best tier.
func findMatch(data []byte, old string) (start, end int, tier MatchTier, count int, err error) {
	tiers := []struct {
		t MatchTier
		f func([]byte) (string, []int)
	}{
		{MatchExact, func(b []byte) (string, []int) { return string(b), identity(len(b)) }},
		{MatchCrlfLf, crlfView},
		{MatchUnicode, unicodeView},
		{MatchTrailingWs, func(b []byte) (string, []int) { return lineView(b, false, true, false) }},
		{MatchIndent, func(b []byte) (string, []int) { return lineView(b, true, false, false) }},
		{MatchLineNumberPrefix, func(b []byte) (string, []int) { return lineView(b, false, false, true) }},
	}
	for _, tv := range tiers {
		view, mapping := tv.f(data)
		q := normalizeTierOld(tv.t, old)
		idx := strings.Index(view, q)
		if idx < 0 {
			continue
		}
		n := strings.Count(view, q)
		s := mapping[idx]
		e := mapping[idx+len(q)]
		return s, e, tv.t, n, nil
	}
	return 0, 0, MatchExact, 0, nil
}

func normalizeTierOld(t MatchTier, old string) string {
	switch t {
	case MatchCrlfLf:
		return strings.ReplaceAll(old, "\r\n", "\n")
	case MatchUnicode:
		return norm.NFKC.String(old)
	case MatchTrailingWs:
		v, _ := lineView([]byte(old), false, true, false)
		return v
	case MatchIndent:
		v, _ := lineView([]byte(old), true, false, false)
		return v
	case MatchLineNumberPrefix:
		v, _ := lineView([]byte(old), false, false, true)
		return v
	default:
		return old
	}
}

func findAll(data []byte, old string) [][2]int {
	view, mapping := crlfViewIfNeeded(data)
	old = normalizeTierOld(MatchCrlfLf, old)
	var out [][2]int
	for from := 0; ; {
		i := strings.Index(view[from:], old)
		if i < 0 {
			break
		}
		i += from
		out = append(out, [2]int{mapping[i], mapping[i+len(old)]})
		from = i + len(old)
	}
	if len(out) == 0 && string(data) != view {
		return [][2]int{{0, 0}} // should not happen; callers re-check
	}
	return out
}

func crlfViewIfNeeded(data []byte) (string, []int) {
	if bytes.Contains(data, []byte("\r\n")) {
		return crlfView(data)
	}
	return string(data), identity(len(data))
}

func identity(n int) []int {
	m := make([]int, n+1)
	for i := range m {
		m[i] = i
	}
	return m
}

func crlfView(data []byte) (string, []int) {
	var b strings.Builder
	m := make([]int, 0, len(data)+1)
	for i := 0; i < len(data); {
		if i+1 < len(data) && data[i] == '\r' && data[i+1] == '\n' {
			b.WriteByte('\n')
			m = append(m, i)
			i += 2
			continue
		}
		b.WriteByte(data[i])
		m = append(m, i)
		i++
	}
	m = append(m, len(data))
	return b.String(), m
}

func lineView(data []byte, trimLeading, trimTrailing, stripLineNumber bool) (string, []int) {
	s := string(data)
	lines := strings.SplitAfter(s, "\n")
	var b strings.Builder
	m := make([]int, 0, len(s)+1)
	pos := 0
	for _, line := range lines {
		if line == "" {
			continue
		}
		start := pos
		body := strings.TrimSuffix(line, "\n")
		prefix := 0
		if stripLineNumber {
			for prefix < len(body) {
				if body[prefix] == ' ' || (body[prefix] >= '0' && body[prefix] <= '9') {
					prefix++
					continue
				}
				if strings.HasPrefix(body[prefix:], "→") {
					prefix += len("→")
					continue
				}
				break
			}
		}
		core := body[prefix:]
		lead := 0
		if trimLeading {
			for lead < len(core) && (core[lead] == ' ' || core[lead] == '\t') {
				lead++
			}
		}
		trail := len(core)
		if trimTrailing {
			for trail > lead && (core[trail-1] == ' ' || core[trail-1] == '\t') {
				trail--
			}
		}
		out := core[lead:trail]
		start += prefix + lead
		for i := 0; i < len(out); i++ {
			b.WriteByte(out[i])
			m = append(m, start+i)
		}
		if strings.HasSuffix(line, "\n") {
			b.WriteByte('\n')
			m = append(m, pos+len(line)-1)
		}
		pos += len(line)
	}
	m = append(m, len(data))
	return b.String(), m
}

func unicodeView(data []byte) (string, []int) {
	var b strings.Builder
	m := make([]int, 0, len(data)+1)
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		ns := norm.NFKC.String(string(r))
		for j := 0; j < len(ns); j++ {
			m = append(m, i)
		}
		b.WriteString(ns)
		i += size
	}
	m = append(m, len(data))
	return b.String(), m
}
