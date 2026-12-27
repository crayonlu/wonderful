// Package roster's git helper resolves the active branch from the filesystem
// alone: no subprocess, no external dependency (issue 0835).
package roster

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxGitParents  = 16
	maxGitReadSize = 4096
	shortSHALen    = 7
	gitProbeTTL    = 100 * time.Millisecond
	gitProbeMax    = 4096
)

// dirMisses caches "this directory has no .git entry" probes for a short TTL.
// Positive lookups always re-read .git/HEAD so branch switches and detached
// HEAD changes are visible immediately. The cache keeps 100-session roster
// recomputation under the 5ms budget without spawning a subprocess.
var dirMisses = struct {
	mu   sync.Mutex
	seen map[string]time.Time
}{seen: map[string]time.Time{}}

func hasDotGit(dir string) bool {
	now := time.Now()
	dirMisses.mu.Lock()
	at, ok := dirMisses.seen[dir]
	dirMisses.mu.Unlock()
	if ok && now.Sub(at) < gitProbeTTL {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	dirMisses.mu.Lock()
	defer dirMisses.mu.Unlock()
	if err == nil {
		delete(dirMisses.seen, dir)
		return true
	}
	if len(dirMisses.seen) >= gitProbeMax {
		for k, t := range dirMisses.seen {
			if now.Sub(t) >= gitProbeTTL {
				delete(dirMisses.seen, k)
			}
		}
		if len(dirMisses.seen) >= gitProbeMax {
			dirMisses.seen = map[string]time.Time{}
		}
	}
	dirMisses.seen[dir] = now
	return false
}

// ReadGitBranch returns the branch name (or 7-char short SHA for a detached
// HEAD) for cwd, walking at most 16 parent directories. It handles ordinary
// .git directories and git worktrees whose .git file points at a gitdir.
// Missing repositories and any I/O error yield "" — never an error, never exec.
func ReadGitBranch(cwd string) string {
	if cwd == "" {
		return ""
	}
	dir := filepath.Clean(cwd)
	for i := 0; i < maxGitParents; i++ {
		if !hasDotGit(dir) {
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
			continue
		}
		dotGit := filepath.Join(dir, ".git")
		info, err := os.Stat(dotGit)
		if err != nil {
			return ""
		}
		headPath := ""
		switch {
		case info.IsDir():
			headPath = filepath.Join(dotGit, "HEAD")
		case info.Mode().IsRegular():
			if gitdir := resolveGitdirFile(dotGit, dir); gitdir != "" {
				headPath = filepath.Join(gitdir, "HEAD")
			}
		}
		if headPath != "" {
			return branchFromHEAD(readFirstLine(headPath))
		}
		return ""
	}
	return ""
}

// resolveGitdirFile reads `gitdir: <path>` from a worktree's .git file.
func resolveGitdirFile(dotGit, dir string) string {
	const prefix = "gitdir:"
	line := readFirstLine(dotGit)
	if !strings.HasPrefix(line, prefix) {
		return ""
	}
	target := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if target == "" || strings.ContainsRune(target, 0) {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	return target
}

// readFirstLine reads at most 4 KiB and returns the trimmed first line.
func readFirstLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxGitReadSize))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

// branchFromHEAD parses a HEAD line into a branch name or short detached SHA.
func branchFromHEAD(line string) string {
	const refPrefix = "ref: refs/heads/"
	if strings.HasPrefix(line, refPrefix) {
		branch := strings.TrimSpace(strings.TrimPrefix(line, refPrefix))
		if branch != "" && !strings.ContainsAny(branch, " \t\r\n\x00") {
			return branch
		}
		return ""
	}
	if len(line) >= 40 && isHex(line) {
		return strings.ToLower(line[:shortSHALen])
	}
	return ""
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}
