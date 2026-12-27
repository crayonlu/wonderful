// Package gate implements the mechanical dependency-boundary rules of ADR 0007
// and issue 0804. It is pure stdlib so the tests can verify the classifier
// itself as well as the real module dependency graph.
package gate

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const RootModule = "github.com/crayonlu/wonderful"

// Edge is one import edge inside a Go module.
type Edge struct {
	FromPkg    string
	ImportPath string
}

var serverForbidden = map[string]bool{
	RootModule + "/internal/wfengine":   true,
	RootModule + "/internal/wfask":      true,
	RootModule + "/internal/wfapproval": true,
	RootModule + "/internal/wfplan":     true,
}

// Classify returns (rule, violated) for one import edge in a given module.
// module is one of "root", "server", "tui".
func Classify(module, fromPkg, importPath string) (string, bool) {
	switch module {
	case "tui":
		// Imports within the tui module itself are allowed; the root module's
		// engine and server packages are not.
		if importPath == RootModule ||
			(strings.HasPrefix(importPath, RootModule+"/") &&
				!strings.HasPrefix(importPath, RootModule+"/tui/") &&
				importPath != RootModule+"/tui") {
			return "tui-imports-root-or-server", true
		}
	case "server":
		if strings.Contains(fromPkg, "/tests") || strings.HasSuffix(fromPkg, "/proto") {
			return "", false
		}
		if serverForbidden[importPath] {
			return "server-imports-engine-internal", true
		}
	case "root":
		if strings.HasPrefix(importPath, RootModule+"/server") || strings.HasPrefix(importPath, RootModule+"/tui") {
			return "core-imports-ui-module", true
		}
	}
	return "", false
}

// CheckEdges classifies every edge and returns human-readable violations.
func CheckEdges(module string, edges []Edge) []string {
	var out []string
	for _, e := range edges {
		if rule, bad := Classify(module, e.FromPkg, e.ImportPath); bad {
			out = append(out, fmt.Sprintf("%s: %s -> %s", rule, e.FromPkg, e.ImportPath))
		}
	}
	return out
}

// ModuleEdges runs `go list -deps -json ./...` in dir and returns the direct
// import edges of packages that belong to the module in dir. Dependencies
// pulled in from other modules (for example the root module's own internal
// packages) are not judged here: each module's boundary rule is enforced by
// its own check, and judging a dependency's internal edges would flag the
// approved seam package `internal/wfrun` for importing engine internals.
func ModuleEdges(dir string) ([]Edge, error) {
	cmd := exec.Command("go", "list", "-deps", "-json", "./...")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("go list in %s: %v: %s", dir, err, ee.Stderr)
		}
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var edges []Edge
	for dec.More() {
		var p struct {
			ImportPath string
			Imports    []string
			ImportMap  map[string]string
			Module     *struct {
				Path string
				Main bool
			}
		}
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		if p.Module == nil || !p.Module.Main {
			continue
		}
		for _, imp := range p.Imports {
			if target, ok := p.ImportMap[imp]; ok {
				imp = target
			}
			edges = append(edges, Edge{FromPkg: p.ImportPath, ImportPath: imp})
		}
	}
	return edges, nil
}

// TuiGoModHasRootDependency parses the tui module's go.mod require/replace
// lines and reports any reference back to the root or server module.
func TuiGoModHasRootDependency(path string) (bool, string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "//") {
			continue
		}
		if (strings.HasPrefix(line, "require ") || strings.HasPrefix(line, "replace ")) &&
			strings.Contains(line, RootModule) {
			return true, line, nil
		}
	}
	// Multi-line require blocks: check indented lines that name the root module.
	inBlock := false
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "require (") || strings.HasPrefix(line, "replace (") {
			inBlock = true
			continue
		}
		if inBlock && line == ")" {
			inBlock = false
			continue
		}
		if inBlock && strings.HasPrefix(line, RootModule) {
			return true, line, nil
		}
	}
	return false, "", nil
}

// ModuleDir returns the repository root relative to a test package directory.
func ModuleDir(from string, parts ...string) string {
	abs, err := filepath.Abs(filepath.Join(append([]string{from}, parts...)...))
	if err != nil {
		return ""
	}
	return abs
}
