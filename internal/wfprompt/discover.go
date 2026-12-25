package wfprompt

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

// DefaultInstructionFiles is the discovery order inside one directory.
var DefaultInstructionFiles = []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md"}

// InstructionFile is one discovered instruction file after imports are inlined.
type InstructionFile struct {
	Path  string
	Rel   string
	SHA   string
	Depth int
	Text  string
}

// FindGitRoot walks up from dir looking for a .git entry.
func FindGitRoot(dir string) string {
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(abs, ".git")); err == nil {
			return abs
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return ""
		}
		abs = parent
	}
}

// DiscoverInstructions walks from `from` up to `stop` (inclusive) and returns
// instruction files outermost-first. A missing file is normal; an unreadable
// one is WF4403. `stop` empty means the volume root.
func DiscoverInstructions(from, stop string, names []string, maxDepth int) ([]InstructionFile, error) {
	if from == "" {
		return nil, nil
	}
	if len(names) == 0 {
		names = DefaultInstructionFiles
	}
	if maxDepth <= 0 {
		maxDepth = 4
	}
	fromAbs, err := filepath.Abs(from)
	if err != nil {
		return nil, err
	}
	stopAbs := ""
	if stop != "" {
		if s, err := filepath.Abs(stop); err == nil {
			stopAbs = s
		}
	}
	var dirs []string
	dir := fromAbs
	for {
		dirs = append(dirs, dir)
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		if stopAbs != "" && dir == stopAbs {
			break
		}
		dir = parent
	}
	// Outermost first so project-specific rules come last.
	for i, j := 0, len(dirs)-1; i < j; i, j = i+1, j-1 {
		dirs[i], dirs[j] = dirs[j], dirs[i]
	}
	seen := map[string]bool{}
	var out []InstructionFile
	for _, d := range dirs {
		for _, name := range names {
			path := filepath.Join(d, name)
			info, err := os.Stat(path)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return nil, unreadable(path, err)
			}
			if info.IsDir() {
				return nil, unreadable(path, fmt.Errorf("is a directory"))
			}
			canonical, _ := filepath.EvalSymlinks(path)
			if canonical == "" {
				canonical = path
			}
			if seen[canonical] {
				continue
			}
			seen[canonical] = true
			rel, err := filepath.Rel(fromAbs, path)
			if err != nil || strings.HasPrefix(rel, "..") {
				rel = path
			}
			text, files, err := expandFile(path, fromAbs, 0, maxDepth, map[string]bool{})
			if err != nil {
				return nil, err
			}
			if len(files) > 0 {
				files[0].Rel = filepath.ToSlash(rel)
				files[0].Text = text
			}
			out = append(out, files...)
		}
	}
	return out, nil
}

// expandFile inlines @path imports and escapes leading angle brackets.
func expandFile(path, root string, depth, maxDepth int, stack map[string]bool) (string, []InstructionFile, error) {
	if depth > maxDepth {
		return "", nil, &wfcore.WFError{Code: wfcore.WF4402, Op: "import_depth",
			Msg: fmt.Sprintf("import depth exceeds %d at %s", maxDepth, path)}
	}
	canonical, _ := filepath.EvalSymlinks(path)
	if canonical == "" {
		canonical = path
	}
	if stack[canonical] {
		return "", nil, &wfcore.WFError{Code: wfcore.WF4402, Op: "import_cycle",
			Msg: "import cycle at " + path}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", nil, unreadable(path, err)
	}
	stack[canonical] = true
	defer delete(stack, canonical)

	sum := sha256.Sum256(b)
	rel, err := filepath.Rel(root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = path
	}
	files := []InstructionFile{{
		Path: path, Rel: filepath.ToSlash(rel), SHA: hex.EncodeToString(sum[:]), Depth: depth,
	}}
	var out strings.Builder
	for _, line := range strings.Split(string(b), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "@") && len(trimmed) > 1 {
			importPath := strings.TrimSpace(strings.TrimPrefix(trimmed, "@"))
			target, err := resolveImport(path, root, importPath)
			if err != nil {
				return "", nil, err
			}
			text, nested, err := expandFile(target, root, depth+1, maxDepth, stack)
			if err != nil {
				return "", nil, err
			}
			files = append(files, nested...)
			out.WriteString(text)
			out.WriteString("\n")
			continue
		}
		out.WriteString(escapeLeadingLT(line))
		out.WriteString("\n")
	}
	return neutralizeHarnessTags(strings.TrimRight(out.String(), "\n")), files, nil
}

// harnessTagRE matches open/close tags the harness itself uses for context
// framing, in either hyphen or underscore form and any case. Borrowed from
// grok-build's neutralize_reminder_tags: escaping only leading '<' lets an
// inline </system-reminder> or <runtime-context> forge a harness block.
var harnessTagRE = regexp.MustCompile(`(?i)</?(system-reminder|system_reminder|runtime-context|runtime_context)>`)

func neutralizeHarnessTags(s string) string {
	return harnessTagRE.ReplaceAllStringFunc(s, func(tag string) string {
		return "&lt;" + tag[1:]
	})
}

// resolveImport keeps imports inside the workspace root.
func resolveImport(from, root, rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", &wfcore.WFError{Code: wfcore.WF4402, Op: "absolute_import",
			Msg: "import must be relative: " + rel}
	}
	target := filepath.Join(filepath.Dir(from), rel)
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if targetAbs != rootAbs && !strings.HasPrefix(targetAbs, rootAbs+string(filepath.Separator)) {
		return "", &wfcore.WFError{Code: wfcore.WF4402, Op: "import_escape",
			Msg: "import escapes the workspace: " + rel}
	}
	return targetAbs, nil
}

// escapeLeadingLT neutralises harness-style tags in untrusted content.
func escapeLeadingLT(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i < len(line) && line[i] == '<' {
		return line[:i] + "&lt;" + line[i+1:]
	}
	return line
}

func unreadable(path string, err error) error {
	return &wfcore.WFError{Code: wfcore.WF4403, Op: "instruction_unreadable",
		Msg: fmt.Sprintf("cannot read instruction file %s: %v", path, err)}
}
