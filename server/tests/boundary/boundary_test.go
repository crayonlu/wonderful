package boundary_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/server/gate"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	return gate.ModuleDir(".", "..", "..", "..")
}

func TestBoundaryRulesClassifyEdges(t *testing.T) {
	cases := []struct {
		module, from, imp, rule string
		bad                     bool
	}{
		{"tui", "tui/view", gate.RootModule + "/internal/wfcore", "tui-imports-root-or-server", true},
		{"tui", "tui/view", gate.RootModule + "/server/proto", "tui-imports-root-or-server", true},
		{"tui", "tui/view", "charm.land/bubbletea/v2", "", false},
		{"server", "server/app", gate.RootModule + "/internal/wfengine", "server-imports-engine-internal", true},
		{"server", "server/proto", gate.RootModule + "/internal/wfengine", "", false},
		{"server", "server/app", gate.RootModule + "/internal/wfcore", "", false},
		{"root", "internal/wfrun", gate.RootModule + "/tui/view", "core-imports-ui-module", true},
		{"root", "internal/wfrun", "modernc.org/sqlite", "", false},
	}
	for _, tc := range cases {
		rule, bad := gate.Classify(tc.module, tc.from, tc.imp)
		if bad != tc.bad || rule != tc.rule {
			t.Errorf("Classify(%q,%q,%q) = (%q,%v), want (%q,%v)",
				tc.module, tc.from, tc.imp, rule, bad, tc.rule, tc.bad)
		}
	}
}

func TestBoundaryDetectorCatchesNegativeFixture(t *testing.T) {
	violations := gate.CheckEdges("tui", []gate.Edge{
		{FromPkg: "tui/view", ImportPath: "charm.land/bubbletea/v2"},
		{FromPkg: "tui/app", ImportPath: gate.RootModule + "/internal/wfengine"},
		{FromPkg: "tui/app", ImportPath: gate.RootModule + "/server/proto"},
	})
	if len(violations) != 2 {
		t.Fatalf("expected 2 violations, got %v", violations)
	}
	v := gate.CheckEdges("server", []gate.Edge{
		{FromPkg: "server/app", ImportPath: gate.RootModule + "/internal/wfask"},
	})
	if len(v) != 1 || !strings.Contains(v[0], "server-imports-engine-internal") {
		t.Fatalf("server violation not detected: %v", v)
	}
}

func TestTuiModuleHasNoRootModuleDependency(t *testing.T) {
	root := repoRoot(t)
	bad, line, err := gate.TuiGoModHasRootDependency(filepath.Join(root, "tui", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if bad {
		t.Fatalf("tui/go.mod references root/server module: %s", line)
	}
	edges, err := gate.ModuleEdges(filepath.Join(root, "tui"))
	if err != nil {
		t.Fatal(err)
	}
	if v := gate.CheckEdges("tui", edges); len(v) > 0 {
		t.Fatalf("tui dependency graph violations: %v", v)
	}
	for _, e := range edges {
		if strings.HasPrefix(e.ImportPath, gate.RootModule) &&
			!strings.HasPrefix(e.ImportPath, gate.RootModule+"/tui/") &&
			e.ImportPath != gate.RootModule+"/tui" {
			t.Fatalf("tui depends on %s", e.ImportPath)
		}
	}
}

func TestServerImportsOnlySeams(t *testing.T) {
	edges, err := gate.ModuleEdges(filepath.Join(repoRoot(t), "server"))
	if err != nil {
		t.Fatal(err)
	}
	if v := gate.CheckEdges("server", edges); len(v) > 0 {
		t.Fatalf("server dependency graph violations: %v", v)
	}
}

func TestHeadlessBinaryHasZeroUIDeps(t *testing.T) {
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "wf")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/wf")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build wf: %v\n%s", err, out)
	}
	info, err := exec.Command("go", "version", "-m", bin).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"bubbletea", "lipgloss", "glamour"} {
		if strings.Contains(string(info), banned) {
			t.Fatalf("headless wf binary contains %s", banned)
		}
	}
	// Ensure the root module also has no reverse import of the sub-modules.
	edges, err := gate.ModuleEdges(root)
	if err != nil {
		t.Fatal(err)
	}
	if v := gate.CheckEdges("root", edges); len(v) > 0 {
		t.Fatalf("core reverse dependency violations: %v", v)
	}
}
