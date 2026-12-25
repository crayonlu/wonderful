package wftool_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// descTool is a tool that carries a model-facing description, like an MCP tool.
type descTool struct {
	desc   string
	schema string
}

func (t descTool) Schema() json.RawMessage { return json.RawMessage(t.schema) }
func (t descTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (t descTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (t descTool) IsReadOnly() bool                          { return true }
func (t descTool) RequiresUserInteraction() bool             { return false }
func (t descTool) Description() string                       { return t.desc }
func (t descTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Content: "ok"}, nil
}

const objSchema = `{"type":"object","properties":{}}`

func addMCPTools(t *testing.T, r *wftool.Registry, n int, prefix string) {
	t.Helper()
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("mcp__srv__%s%d", prefix, i)
		if err := r.RegisterFrom("mcp:srv", name, descTool{
			desc:   fmt.Sprintf("widget %s number %d", prefix, i),
			schema: objSchema,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func catalogNames(cat []wfcore.ToolDoc) []string {
	out := make([]string, 0, len(cat))
	for _, d := range cat {
		out = append(out, d.Name)
	}
	return out
}

func hasName(cat []wfcore.ToolDoc, name string) bool {
	for _, d := range cat {
		if d.Name == name {
			return true
		}
	}
	return false
}

// AC-01: below the threshold the catalog is exactly what it was before folding.
func TestCatalogUnfoldedBelowThreshold(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: 32})
	if err := r.Register("read", okTool(pathSchema)); err != nil {
		t.Fatal(err)
	}
	addMCPTools(t, r, 5, "t")

	cat := r.Catalog()
	if len(cat) != 6 {
		t.Fatalf("catalog = %v, want 6 entries (5 mcp + read)", catalogNames(cat))
	}
	if hasName(cat, "search_tools") {
		t.Fatal("search_tools must not appear below the fold threshold")
	}
	if !hasName(cat, "mcp__srv__t0") {
		t.Fatal("mcp tools must be listed below the threshold")
	}
}

// AC-02: above the threshold only built-ins (and search_tools) are listed.
func TestCatalogFoldsAboveThreshold(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: 32})
	for _, n := range []string{"read", "write", "run_shell"} {
		if err := r.Register(n, okTool(pathSchema)); err != nil {
			t.Fatal(err)
		}
	}
	addMCPTools(t, r, 40, "t")

	cat := r.Catalog()
	names := catalogNames(cat)
	for _, n := range []string{"read", "write", "run_shell", "search_tools"} {
		if !hasName(cat, n) {
			t.Fatalf("folded catalog must contain %q, got %v", n, names)
		}
	}
	for _, n := range names {
		if strings.HasPrefix(n, "mcp__") {
			t.Fatalf("folded catalog leaks deferred tool %q: %v", n, names)
		}
	}
	if len(names) != 4 {
		t.Fatalf("folded catalog = %v, want 3 built-ins + search_tools", names)
	}

	// The search_tools entry must carry a schema so the model can call it.
	for _, d := range cat {
		if d.Name == "search_tools" && len(d.Schema) == 0 {
			t.Fatal("search_tools has no schema")
		}
	}
	// KnownNames includes search_tools only while folding.
	if !contains(r.KnownNames(), "search_tools") {
		t.Fatal("KnownNames must include search_tools while folding")
	}
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// AC-03: a search hit activates the tool and returns its full schema.
func TestSearchToolsActivatesAndReturnsSchema(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: 32})
	if err := r.Register("read", okTool(pathSchema)); err != nil {
		t.Fatal(err)
	}
	addMCPTools(t, r, 40, "t")
	// One distinctive tool worth finding.
	if err := r.RegisterFrom("mcp:git", "mcp__git__commit",
		descTool{desc: "Commit staged changes to the repository", schema: objSchema}); err != nil {
		t.Fatal(err)
	}

	args := json.RawMessage(`{"query":"commit repository"}`)
	res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "s1", Name: "search_tools", Args: args},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].IsError {
		t.Fatalf("search failed: %+v", res)
	}
	var payload struct {
		Tools []struct {
			Name   string          `json:"name"`
			Source string          `json:"source"`
			Schema json.RawMessage `json:"schema"`
		} `json:"tools"`
		Matched int `json:"matched"`
	}
	if err := json.Unmarshal([]byte(res[0].Content), &payload); err != nil {
		t.Fatalf("search result is not JSON: %v (%q)", err, res[0].Content)
	}
	if payload.Matched == 0 {
		t.Fatalf("no match for a distinctive description: %q", res[0].Content)
	}
	if payload.Tools[0].Name != "mcp__git__commit" {
		t.Fatalf("top match = %q, want mcp__git__commit", payload.Tools[0].Name)
	}
	if payload.Tools[0].Source != "mcp:git" {
		t.Fatalf("source = %q, want mcp:git", payload.Tools[0].Source)
	}
	if len(payload.Tools[0].Schema) == 0 {
		t.Fatal("search result omits the tool schema")
	}

	// Activation makes it visible on the next catalog build.
	cat := r.Catalog()
	if !hasName(cat, "mcp__git__commit") {
		t.Fatalf("activated tool missing from catalog: %v", catalogNames(cat))
	}
	// Non-matching deferred tools stay hidden.
	if hasName(cat, "mcp__srv__t0") {
		t.Fatal("unrelated deferred tool became visible")
	}
}

// AC-04: a miss returns an empty list and activates nothing.
func TestSearchToolsNoMatch(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: 32})
	if err := r.Register("read", okTool(pathSchema)); err != nil {
		t.Fatal(err)
	}
	addMCPTools(t, r, 40, "t")

	res, err := r.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "s1", Name: "search_tools", Args: json.RawMessage(`{"query":"zzzznomatch"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Matched int `json:"matched"`
	}
	if err := json.Unmarshal([]byte(res[0].Content), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Matched != 0 {
		t.Fatalf("matched = %d, want 0", payload.Matched)
	}
	if hasName(r.Catalog(), "mcp__srv__t0") {
		t.Fatal("a miss must not activate tools")
	}
}

// Folding can be disabled outright, which restores the pre-1101 catalog.
func TestFoldDisabledByNegativeThreshold(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: -1})
	addMCPTools(t, r, 100, "t")
	cat := r.Catalog()
	if len(cat) != 100 {
		t.Fatalf("catalog = %d entries, want 100 (folding disabled)", len(cat))
	}
	if hasName(cat, "search_tools") {
		t.Fatal("search_tools must not appear when folding is disabled")
	}
}

// AlwaysVisible keeps a named sourced tool out of the fold.
func TestAlwaysVisibleKeepsTool(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: 4, AlwaysVisible: []string{"mcp__srv__t0"}})
	addMCPTools(t, r, 10, "t")
	cat := r.Catalog()
	if !hasName(cat, "mcp__srv__t0") {
		t.Fatalf("always-visible tool was folded: %v", catalogNames(cat))
	}
	if hasName(cat, "mcp__srv__t1") {
		t.Fatal("non always-visible tool was not folded")
	}
}

// Built-in tools are never folded, no matter how many there are.
func TestBuiltinsNeverFold(t *testing.T) {
	r := wftool.New(wftool.Options{FoldThreshold: 4})
	for i := 0; i < 30; i++ {
		if err := r.Register(fmt.Sprintf("builtin%d", i), okTool(pathSchema)); err != nil {
			t.Fatal(err)
		}
	}
	cat := r.Catalog()
	if len(cat) != 30 {
		t.Fatalf("catalog = %d, want 30 built-ins (built-ins never fold)", len(cat))
	}
	if hasName(cat, "search_tools") {
		t.Fatal("search_tools appeared without any externally sourced tools")
	}
}
