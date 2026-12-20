// Package wfsearch implements the search tools (issue 0304): grep/glob/list_dir/fuzzy.
package wfsearch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	gitignore "github.com/sabhiram/go-gitignore"
	"github.com/sahilm/fuzzy"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// OutputMode is grep's model-visible output shape.
type OutputMode string

const (
	OutputContent          OutputMode = "content"
	OutputFilesWithMatches OutputMode = "files_with_matches"
	OutputCount            OutputMode = "count"
)

// Config controls search.
type Config struct {
	RespectGitignore    bool
	GrepDefaultLines    int
	GrepMaxLines        int
	GrepMaxOutputBytes  int
	GrepMaxCharsPerLine int
	GlobDefaultLimit    int
	ListDirMaxChars     int
	ListDirMaxItems     int
	FuzzyDisabled       bool
}

func (c Config) withDefaults() Config {
	if c.GrepDefaultLines <= 0 {
		c.GrepDefaultLines = 200
	}
	if c.GrepMaxLines <= 0 {
		c.GrepMaxLines = 2000
	}
	if c.GrepMaxOutputBytes <= 0 {
		c.GrepMaxOutputBytes = 40000
	}
	if c.GrepMaxCharsPerLine <= 0 {
		c.GrepMaxCharsPerLine = 1000
	}
	if c.GlobDefaultLimit <= 0 {
		c.GlobDefaultLimit = 1000
	}
	if c.ListDirMaxChars <= 0 {
		c.ListDirMaxChars = 10000
	}
	if c.ListDirMaxItems <= 0 {
		c.ListDirMaxItems = 100000
	}
	return c
}

// Requests.
type GrepReq struct {
	Pattern         string
	Path            *string
	Glob            *string
	CaseInsensitive bool
	Literal         bool
	Multiline       bool
	Before          *int
	After           *int
	Context         *int
	OutputMode      OutputMode
	HeadLimit       *int
}
type GlobReq struct {
	Pattern string
	Path    *string
	Limit   *int
}
type ListDirReq struct {
	Path  *string
	Limit *int
}

// Outputs.
type GrepOut struct {
	Text string
	More int
}
type GlobOut struct {
	Paths []string
	Text  string
	More  int
}
type ListDirOut struct {
	Text string
	More int
}

// Service is the in-process search implementation.
type Service struct {
	root string
	cfg  Config
}

func New(root string, cfg Config) (*Service, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	return &Service{root: filepath.Clean(abs), cfg: cfg.withDefaults()}, nil
}

func (s *Service) Root() string { return s.root }

func (s *Service) abs(p *string) (string, error) {
	if p == nil || *p == "" {
		return s.root, nil
	}
	abs := *p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.root, abs)
	}
	abs = filepath.Clean(abs)
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	rel, err := filepath.Rel(s.root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", &wfcore.WFError{Code: wfcore.WF3402, Op: "path_outside_workspace", Msg: "path outside workspace: " + *p}
	}
	return abs, nil
}

func (s *Service) ignoreMatchers() []*gitignore.GitIgnore {
	if !s.cfg.RespectGitignore {
		return nil
	}
	var out []*gitignore.GitIgnore
	for _, name := range []string{".gitignore", ".ignore"} {
		p := filepath.Join(s.root, name)
		if _, err := os.Stat(p); err == nil {
			if gi, err := gitignore.CompileIgnoreFile(p); err == nil {
				out = append(out, gi)
			}
		}
	}
	return out
}

func (s *Service) ignored(rel string, ms []*gitignore.GitIgnore) bool {
	for _, m := range ms {
		if m.MatchesPath(rel) {
			return true
		}
	}
	return false
}

func (s *Service) rel(abs string) string {
	r, err := filepath.Rel(s.root, abs)
	if err != nil {
		return abs
	}
	return filepath.ToSlash(r)
}

func (s *Service) walkFiles(ctx context.Context, base string, ms []*gitignore.GitIgnore, fn func(abs, rel string) error) error {
	return filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel := s.rel(p)
		if d_IsDir(d) {
			if p != base && s.ignored(rel+"/", ms) {
				return filepath.SkipDir
			}
			return nil
		}
		if s.ignored(rel, ms) {
			return nil
		}
		return fn(p, rel)
	})
}

func d_IsDir(d os.DirEntry) bool { return d.IsDir() }

// Grep searches file contents with stable (path,line) ordering.
func (s *Service) Grep(ctx context.Context, req GrepReq) (*GrepOut, error) {
	base, err := s.abs(req.Path)
	if err != nil {
		return nil, err
	}
	expr := req.Pattern
	if req.Literal {
		expr = regexp.QuoteMeta(expr)
	}
	if req.CaseInsensitive {
		expr = "(?i)" + expr
	}
	if req.Multiline {
		expr = "(?s)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF3401, Op: "invalid_pattern", Msg: err.Error()}
	}
	before, after := 0, 0
	if req.Before != nil {
		before = *req.Before
	}
	if req.After != nil {
		after = *req.After
	}
	if req.Context != nil && req.Before == nil && req.After == nil {
		before, after = *req.Context, *req.Context
	}
	mode := req.OutputMode
	if mode == "" {
		mode = OutputContent
	}
	limit := s.cfg.GrepDefaultLines
	if req.HeadLimit != nil {
		limit = *req.HeadLimit
	}
	if mode != OutputContent {
		limit = 500
		if req.HeadLimit != nil {
			limit = *req.HeadLimit
		}
	}
	ms := s.ignoreMatchers()
	var recs []lineRec
	files := map[string]bool{}
	counts := map[string]int{}
	process := func(p, rel string) error {
		if req.Glob != nil && *req.Glob != "" {
			ok, _ := doublestar.Match(*req.Glob, rel)
			if !ok {
				return nil
			}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if strings.IndexByte(string(b), 0) >= 0 {
			return nil
		}
		text := string(b)
		lines := strings.Split(text, "\n")
		if req.Multiline {
			idxs := re.FindAllStringIndex(text, -1)
			for _, idx := range idxs {
				line := 1 + strings.Count(text[:idx[0]], "\n")
				txt := lineAt(lines, line)
				files[rel] = true
				counts[rel]++
				recs = append(recs, lineRec{path: rel, line: line, text: txt, match: true})
			}
			return nil
		}
		for i, line := range lines {
			if !re.MatchString(line) {
				continue
			}
			files[rel] = true
			counts[rel]++
			if mode == OutputContent {
				start, end := i-before, i+after
				if start < 0 {
					start = 0
				}
				if end >= len(lines) {
					end = len(lines) - 1
				}
				for k := start; k <= end; k++ {
					recs = append(recs, lineRec{path: rel, line: k + 1, text: lines[k], match: k == i})
				}
			}
		}
		return nil
	}
	if fi, err := os.Stat(base); err == nil && !fi.IsDir() {
		if err := process(base, s.rel(base)); err != nil {
			return nil, err
		}
	} else if err := s.walkFiles(ctx, base, ms, func(abs, rel string) error { return process(abs, rel) }); err != nil {
		return nil, err
	}

	var b strings.Builder
	more := 0
	switch mode {
	case OutputFilesWithMatches:
		names := keys(files)
		sort.Strings(names)
		if len(names) > limit {
			more = len(names) - limit
			names = names[:limit]
		}
		for _, n := range names {
			b.WriteString(n + "\n")
		}
	case OutputCount:
		names := keys(counts)
		sort.Strings(names)
		if len(names) > limit {
			more = len(names) - limit
			names = names[:limit]
		}
		for _, n := range names {
			fmt.Fprintf(&b, "%s:%d\n", n, counts[n])
		}
	default:
		sort.Slice(recs, func(i, j int) bool {
			if recs[i].path == recs[j].path {
				return recs[i].line < recs[j].line
			}
			return recs[i].path < recs[j].path
		})
		// dedupe context lines
		seen := map[string]bool{}
		out := recs[:0]
		for _, r := range recs {
			key := fmt.Sprintf("%s:%d", r.path, r.line)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, r)
		}
		recs = out
		if len(recs) > limit {
			more = len(recs) - limit
			recs = recs[:limit]
		}
		for _, r := range recs {
			line := r.text
			if len(line) > s.cfg.GrepMaxCharsPerLine {
				line = line[:s.cfg.GrepMaxCharsPerLine]
			}
			sep := ":"
			if !r.match {
				sep = "-"
			}
			fmt.Fprintf(&b, "%s%s%d%s%s\n", r.path, sep, r.line, sep, line)
		}
	}
	if more > 0 {
		fmt.Fprintf(&b, "\n(%d more matches)\n", more)
	}
	text := b.String()
	if len(text) > s.cfg.GrepMaxOutputBytes {
		text = text[:s.cfg.GrepMaxOutputBytes] + "\n(output capped)\n"
	}
	return &GrepOut{Text: text, More: more}, nil
}

type lineRec struct {
	path  string
	line  int
	text  string
	match bool
}

func lineAt(lines []string, n int) string {
	if n <= 0 || n > len(lines) {
		return ""
	}
	return lines[n-1]
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Glob returns files matching a doublestar pattern in stable order.
func (s *Service) Glob(ctx context.Context, req GlobReq) (*GlobOut, error) {
	base, err := s.abs(req.Path)
	if err != nil {
		return nil, err
	}
	limit := s.cfg.GlobDefaultLimit
	if req.Limit != nil {
		limit = *req.Limit
	}
	ms := s.ignoreMatchers()
	var out []string
	_ = s.walkFiles(ctx, base, ms, func(abs, rel string) error {
		ok, _ := doublestar.Match(req.Pattern, rel)
		if ok {
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	more := 0
	if len(out) > limit {
		more = len(out) - limit
		out = out[:limit]
	}
	var b strings.Builder
	for _, p := range out {
		b.WriteString(p + "\n")
	}
	if more > 0 {
		fmt.Fprintf(&b, "\n(%d more files)\n", more)
	}
	return &GlobOut{Paths: out, Text: b.String(), More: more}, nil
}

// ListDir does depth-1 seed then BFS within a character budget.
func (s *Service) ListDir(ctx context.Context, req ListDirReq) (*ListDirOut, error) {
	base, err := s.abs(req.Path)
	if err != nil {
		return nil, err
	}
	ms := s.ignoreMatchers()
	var b strings.Builder
	items := 0
	queue := []string{base}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
		for _, e := range ents {
			abs := filepath.Join(dir, e.Name())
			rel := s.rel(abs)
			if s.ignored(rel+map[bool]string{true: "/", false: ""}[e.IsDir()], ms) {
				continue
			}
			line := rel
			if e.IsDir() {
				line += "/"
				queue = append(queue, abs)
			}
			if items >= s.cfg.ListDirMaxItems {
				return &ListDirOut{Text: b.String(), More: 1}, nil
			}
			if b.Len()+len(line)+1 > s.cfg.ListDirMaxChars {
				return &ListDirOut{Text: b.String(), More: 1}, nil
			}
			b.WriteString(line + "\n")
			items++
			if ctx.Err() != nil {
				return &ListDirOut{Text: b.String(), More: 1}, nil
			}
		}
	}
	return &ListDirOut{Text: b.String()}, nil
}

// FilenameSearch uses fuzzy subsequence matching; if disabled it falls back to
// a sorted prefix/browse list (thread-unavailable degradation).
func (s *Service) FilenameSearch(ctx context.Context, query string, limit int) ([]string, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	ms := s.ignoreMatchers()
	var paths []string
	_ = s.walkFiles(ctx, s.root, ms, func(abs, rel string) error {
		paths = append(paths, rel)
		return nil
	})
	sort.Strings(paths)
	if s.cfg.FuzzyDisabled || query == "" {
		if len(paths) > limit {
			paths = paths[:limit]
		}
		return paths, true, nil
	}
	matches := fuzzy.Find(query, paths)
	out := make([]string, 0, limit)
	for _, m := range matches {
		if len(out) >= limit {
			break
		}
		out = append(out, paths[m.Index])
	}
	return out, false, nil
}
