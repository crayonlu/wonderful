package wfmemory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ValidSlug reports whether name is a safe topic name.
func ValidSlug(name string) bool { return slugPattern.MatchString(name) }

// SafeJoin resolves rel under root and refuses anything that could escape it.
// It rejects absolute paths, "..", NUL, percent-encoded dots and symlinks that
// point outside the root.
func SafeJoin(root, rel string) (string, error) {
	if rel == "" {
		return "", pathErr(root, rel, "empty path")
	}
	if strings.ContainsRune(rel, 0) {
		return "", pathErr(root, rel, "NUL byte")
	}
	if strings.Contains(strings.ToLower(rel), "%2e") {
		return "", pathErr(root, rel, "percent-encoded dot")
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return "", pathErr(root, rel, "absolute path")
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", pathErr(root, rel, "path traversal")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	// macOS temp dirs live behind /var -> /private/var; compare resolved roots
	// so a legitimate path is not mistaken for an escape.
	rootResolved := rootAbs
	if r, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootResolved = r
	}
	target := filepath.Join(rootAbs, clean)
	if !within(rootAbs, target) {
		return "", pathErr(root, rel, "outside root")
	}
	// Resolve the deepest existing ancestor so a symlinked directory cannot
	// smuggle the write outside the root.
	dir := filepath.Dir(target)
	for {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			if !within(rootResolved, filepath.Join(resolved, filepath.Base(target))) {
				return "", pathErr(root, rel, "symlink escape")
			}
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return target, nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func pathErr(root, rel, why string) error {
	return &wfcore.WFError{Code: wfcore.WF4301, Op: "path_escape",
		Msg: fmt.Sprintf("path %q rejected: %s", rel, why), Hint: "paths must stay under " + root}
}

// slugify turns a title into a topic file name.
func slugify(title string) string {
	var b strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = "note"
	}
	if len(s) > 64 {
		s = strings.Trim(s[:64], "-")
	}
	return s
}

// normSHA is the dedup key: lowercased, whitespace-collapsed text.
func normSHA(text string) string {
	n := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	h := sha256.Sum256([]byte(n))
	return hex.EncodeToString(h[:])
}

// shaOf returns the hash of a file's bytes, or "" when it does not exist.
func shaOf(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// atomicWrite writes data via a temp file in the same directory and renames it.
func atomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".wfmem-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		return err
	}
	return os.Rename(name, path)
}
