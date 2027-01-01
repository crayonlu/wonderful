package commands

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sahilm/fuzzy"
)

// ATTrigger starts file completion at a token boundary.
const ATTrigger = "@"

// Scan/result bounds keep completion responsive on large workspaces.
const (
	MaxScanFiles   = 50000
	MaxFileResults = 50
)

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "refs": true, "vendor": true,
	"dist": true, "build": true, ".venv": true, "__pycache__": true,
	"third_party": true,
}

// FileMatch is one completion candidate (directories end with "/").
type FileMatch struct {
	Path  string
	IsDir bool
}

// CompletionToken returns the @-token ending at cursor and its start offset.
// It only triggers at a token boundary (start of line or after whitespace).
func CompletionToken(text string, cursor int) (token string, start int, ok bool) {
	if cursor < 0 || cursor > len(text) {
		return "", 0, false
	}
	i := cursor
	for i > 0 && text[i-1] != ' ' && text[i-1] != '\n' && text[i-1] != '\t' {
		i--
	}
	tok := text[i:cursor]
	if !strings.HasPrefix(tok, ATTrigger) {
		return "", 0, false
	}
	if i > 0 {
		prev := text[i-1]
		if prev != ' ' && prev != '\n' && prev != '\t' {
			return "", 0, false
		}
	}
	return tok, i, true
}

// ApplyFileCompletion replaces the @-token at cursor with @rel (directories get
// a trailing slash) and returns the new text and cursor.
func ApplyFileCompletion(text string, cursor int, rel string, isDir bool) (string, int) {
	_, start, ok := CompletionToken(text, cursor)
	if !ok {
		return text, cursor
	}
	insert := ATTrigger + rel
	if isDir && !strings.HasSuffix(insert, "/") {
		insert += "/"
	}
	out := text[:start] + insert + text[cursor:]
	newCursor := start + len(insert)
	// Separate the completed file token from subsequent words with one space so
	// continued typing neither glues onto the filename nor reopens the popup.
	if !isDir {
		rest := strings.TrimPrefix(text[cursor:], " ")
		out = text[:start] + insert + " " + rest
		newCursor = start + len(insert) + 1
	}
	return out, newCursor
}

// FileCandidates lists workspace candidates matching query, ranked fuzzily.
func FileCandidates(root, query string, maxResults int) ([]FileMatch, error) {
	if maxResults <= 0 {
		maxResults = MaxFileResults
	}
	q := strings.TrimPrefix(strings.TrimSpace(query), ATTrigger)
	var cands []FileMatch
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil // unreadable child: skip, never abort completion
		}
		if path == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() && skipDirs[name] {
			return filepath.SkipDir
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		scanned++
		if scanned > MaxScanFiles {
			return filepath.SkipAll
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			cands = append(cands, FileMatch{Path: rel + "/", IsDir: true})
			return nil
		}
		cands = append(cands, FileMatch{Path: rel})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if q == "" {
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].Path < cands[j].Path })
		if len(cands) > maxResults {
			cands = cands[:maxResults]
		}
		return cands, nil
	}
	paths := make([]string, len(cands))
	for i, c := range cands {
		paths[i] = c.Path
	}
	matches := fuzzy.Find(q, paths)
	out := make([]FileMatch, 0, len(matches))
	for _, m := range matches {
		out = append(out, cands[m.Index])
		if len(out) >= maxResults {
			break
		}
	}
	return out, nil
}

// CWD is a helper for callers that need the session workspace default.
func CWD() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}
