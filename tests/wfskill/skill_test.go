package wfskill_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprompt"
	"github.com/crayonlu/wonderful/internal/wfskill"
)

func writeSkill(t *testing.T, dir, name, description, when, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := "---\nname: " + name + "\ndescription: " + description + "\nwhen: " + when + "\n---\n\n" + body + "\n"
	file := filepath.Join(path, "SKILL.md")
	if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func code(err error) wfcore.WFCode { return wfcore.CodeOf(err) }

// AC-206-02: required fields, the description fallback and the `when` error.
func TestFrontmatterRules(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want wfcore.WFCode
		warn bool
		desc string
	}{
		{"valid", "---\nname: ok\ndescription: d\nwhen: w\n---\n\nbody", "", false, "d"},
		{"missing_when", "---\nname: ok\ndescription: d\n---\n\nbody", wfcore.WF4104, false, ""},
		{"bad_name", "---\nname: Bad Name\ndescription: d\nwhen: w\n---\n\nbody", wfcore.WF4104, false, ""},
		{"no_fence", "name: ok\n", wfcore.WF4104, false, ""},
		{"description_fallback", "---\nname: ok\nwhen: w\n---\n\nfallback paragraph\n\nmore", "", true, "fallback paragraph"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fm, body, warns, err := wfskill.ParseSkill([]byte(tc.doc))
			if tc.want != "" {
				if code(err) != tc.want {
					t.Fatalf("err = %v, want %s", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.warn && len(warns) == 0 {
				t.Fatal("expected a fallback warning")
			}
			if fm.Description != tc.desc {
				t.Fatalf("description = %q, want %q", fm.Description, tc.desc)
			}
			if !strings.Contains(body, "fallback") && tc.name == "description_fallback" {
				t.Fatalf("body = %q", body)
			}
		})
	}
}

// AC-206-01: builtin < user < project, and project discovery stops at the git
// root.
func TestDiscoveryPrecedenceAndGitRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	userDir := filepath.Join(t.TempDir(), "user-skills")
	cwd := filepath.Join(root, "pkg", "app")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	// A skill above the git root must not be read.
	above := filepath.Join(filepath.Dir(root), ".wf", "skills")
	writeSkill(t, above, "outside", "outside", "never", "secret")
	defer os.RemoveAll(above)

	// builtin "review" is overridden by the user root.
	writeSkill(t, userDir, "review", "user review", "user when", "user body")
	// project overrides the user entry.
	writeSkill(t, filepath.Join(cwd, ".wf", "skills"), "review", "project review", "project when", "project body")
	writeSkill(t, filepath.Join(cwd, ".wf", "skills"), "local-only", "local", "local when", "local body")

	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{userDir}
	s := wfskill.Open(cfg, cwd)
	sums, err := s.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]wfskill.SkillSummary{}
	for _, sk := range sums {
		byName[sk.Name] = sk
	}
	if got := byName["review"]; got.Origin != wfskill.OriginProject || got.Description != "project review" {
		t.Fatalf("review = %+v, want project origin", got)
	}
	if _, ok := byName["local-only"]; !ok {
		t.Fatal("project skill not discovered")
	}
	if _, ok := byName["outside"]; ok {
		t.Fatal("discovered a skill above the git root")
	}
	if got := byName["release"]; got.Origin != wfskill.OriginBuiltin {
		t.Fatalf("builtin release = %+v", got)
	}
	if !sortNames(sums) {
		t.Fatal("discovery is not ordered by name")
	}
}

func sortNames(sums []wfskill.SkillSummary) bool {
	for i := 1; i < len(sums); i++ {
		if sums[i-1].Name > sums[i].Name {
			return false
		}
	}
	return true
}

// AC-206-03: the prompt carries summaries only; the body stays out.
func TestSummaryOnlyInDynamicSegment(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".wf", "skills"), "deploy", "Ship a build", "a release is requested", "BODY_SENTINEL do the deploy")
	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{filepath.Join(t.TempDir(), "none")}
	s := wfskill.Open(cfg, cwd)

	asm := assembleWithSkills(t, s)
	prefix := asm.Prefix()
	if strings.Contains(prefix, "BODY_SENTINEL") {
		t.Fatal("skill body leaked into the frozen prefix")
	}
	dyn := asm.DynamicText()
	if !strings.Contains(dyn, "deploy") || !strings.Contains(dyn, "a release is requested") {
		t.Fatalf("summary missing from dynamic context:\n%s", dyn)
	}
	if strings.Contains(dyn, "BODY_SENTINEL") {
		t.Fatal("skill body injected with the summary")
	}
}

func assembleWithSkills(t *testing.T, s *wfskill.Store) *wfprompt.Assembly {
	t.Helper()
	wfprompt.RegisterFactory(wfskill.PromptFactory(s))
	a := wfprompt.NewAssembler(wfprompt.DefaultConfig())
	asm, err := a.Assemble(context.Background(), &wfprompt.Context{Workspace: s.Cwd(), Model: "m", Tools: nil})
	if err != nil {
		t.Fatal(err)
	}
	return asm
}

// AC-206-04: the body is loaded on demand and matches the file digest.
func TestBodyOnDemandMatchesDigest(t *testing.T) {
	cwd := t.TempDir()
	file := writeSkill(t, filepath.Join(cwd, ".wf", "skills"), "deploy", "Ship a build", "release", "BODY_SENTINEL")
	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{filepath.Join(t.TempDir(), "none")}
	s := wfskill.Open(cfg, cwd)
	body, err := s.Load(context.Background(), "deploy")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(file)
	sum := sha256.Sum256(raw)
	if body.Summary.Sha256 != hex.EncodeToString(sum[:]) {
		t.Fatal("summary digest does not match the SKILL.md bytes")
	}
	if !strings.Contains(body.Markdown, "BODY_SENTINEL") || strings.Contains(body.Markdown, "---") {
		t.Fatalf("body = %q", body.Markdown)
	}

	tool := wfskill.Tool{S: s}
	res, err := tool.Invoke(context.Background(), []byte(`{"name":"deploy"}`))
	if err != nil || res.IsError || !strings.Contains(res.Content, "BODY_SENTINEL") {
		t.Fatalf("tool = %+v %v", res, err)
	}
	miss, err := tool.Invoke(context.Background(), []byte(`{"name":"nope"}`))
	if err != nil || !miss.IsError || !strings.Contains(miss.Content, "deploy") {
		t.Fatalf("unknown skill result = %+v", miss)
	}
}

// AC-206-05: over budget is an error, never a truncated block.
func TestBudgetOverflow(t *testing.T) {
	cwd := t.TempDir()
	for i := 0; i < 3; i++ {
		writeSkill(t, filepath.Join(cwd, ".wf", "skills"), fmt.Sprintf("s%d", i), "d", "w", "b")
	}
	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{filepath.Join(t.TempDir(), "none")}
	cfg.MaxSummaries = 2
	s := wfskill.Open(cfg, cwd)
	sums, err := s.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenderSummaries(context.Background(), sums); code(err) != wfcore.WF4105 {
		t.Fatalf("count budget err = %v, want WF4105", err)
	}

	cfg2 := wfskill.DefaultConfig()
	cfg2.Roots = cfg.Roots
	cfg2.MaxSummaryTokens = 5
	s2 := wfskill.Open(cfg2, cwd)
	sums2, _ := s2.Discover(context.Background())
	if _, err := s2.RenderSummaries(context.Background(), sums2); code(err) != wfcore.WF4105 {
		t.Fatalf("token budget err = %v, want WF4105", err)
	}
}

// AC-206-06: an override template must keep the 0205 placeholders.
func TestOverrideKeepsRequiredPlaceholders(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".wf", "skills"), "deploy", "d", "w", "b")
	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{filepath.Join(t.TempDir(), "none")}
	cfg.SummaryTemplate = "Skills:\n{{WF_SKILLS}}\n"
	s := wfskill.Open(cfg, cwd)
	sums, err := s.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenderSummaries(context.Background(), sums); code(err) != wfcore.WF4106 {
		t.Fatalf("missing placeholders err = %v, want WF4106", err)
	}

	cfg.SummaryTemplate = "{{WF_SESSION_HINT}}\n{{WF_TOOL_SCHEMAS}}\n{{WF_SKILLS}}"
	s2 := wfskill.Open(cfg, cwd)
	sums2, _ := s2.Discover(context.Background())
	out, err := s2.RenderSummaries(context.Background(), sums2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "deploy") {
		t.Fatalf("override output = %q", out)
	}
}

// Deterministic rendering (golden).
func TestSummaryRenderingIsDeterministic(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".wf", "skills"), "b-skill", "second", "when b", "b")
	writeSkill(t, filepath.Join(cwd, ".wf", "skills"), "a-skill", "first", "when a", "a")
	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{filepath.Join(t.TempDir(), "none")}
	s := wfskill.Open(cfg, cwd)
	sums, err := s.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.RenderSummaries(context.Background(), sums)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := s.RenderSummaries(context.Background(), sums)
	if first != second {
		t.Fatal("rendering is not deterministic")
	}
	if strings.Index(first, "a-skill") > strings.Index(first, "b-skill") {
		t.Fatal("summaries not sorted by name")
	}
	if !strings.Contains(first, "Call `load_skill`") {
		t.Fatalf("routing hint missing:\n%s", first)
	}
}

// AC-206-07: random catalogs either fit the budget or fail with WF4105.
func TestRandomCatalogsNeverExceedBudget(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	words := []string{"alpha", "beta", "gamma", "delta", "deploy", "review", "build", "test"}
	for i := 0; i < 200; i++ {
		cwd := t.TempDir()
		n := 1 + rng.Intn(12)
		for j := 0; j < n; j++ {
			desc := strings.Repeat(words[rng.Intn(len(words))]+" ", 1+rng.Intn(20))
			writeSkill(t, filepath.Join(cwd, ".wf", "skills"), fmt.Sprintf("s%d", j), desc, "when", "body")
		}
		cfg := wfskill.DefaultConfig()
		cfg.Roots = []string{filepath.Join(t.TempDir(), "none")}
		cfg.MaxSummaries = 8
		cfg.MaxSummaryTokens = 256
		s := wfskill.Open(cfg, cwd)
		sums, err := s.Discover(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.RenderSummaries(context.Background(), sums)
		if err != nil {
			if code(err) != wfcore.WF4105 {
				t.Fatalf("iteration %d: unexpected err %v", i, err)
			}
			continue
		}
		if len(out)/4 > cfg.MaxSummaryTokens {
			t.Fatalf("iteration %d: %d tokens over budget", i, len(out)/4)
		}
	}
}

// A malformed SKILL.md surfaces WF4104 instead of being skipped silently.
func TestMalformedSkillIsWF4104(t *testing.T) {
	cwd := t.TempDir()
	dir := filepath.Join(cwd, ".wf", "skills", "broken")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("no frontmatter"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{filepath.Join(t.TempDir(), "none")}
	s := wfskill.Open(cfg, cwd)
	_, err := s.Discover(context.Background())
	if code(err) != wfcore.WF4104 {
		t.Fatalf("err = %v, want WF4104", err)
	}
}

func BenchmarkSkillCatalog(b *testing.B) {
	cwd := b.TempDir()
	for i := 0; i < 16; i++ {
		dir := filepath.Join(cwd, ".wf", "skills", fmt.Sprintf("skill-%02d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		doc := fmt.Sprintf("---\nname: skill-%02d\ndescription: does thing number %d\nwhen: task %d\n---\n\nbody\n", i, i, i)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(doc), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	cfg := wfskill.DefaultConfig()
	cfg.Roots = []string{filepath.Join(b.TempDir(), "none")}
	cfg.MaxSummaries = 32
	s := wfskill.Open(cfg, cwd)
	sums, err := s.Discover(context.Background())
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	var tokens int
	for i := 0; i < b.N; i++ {
		out, err := s.RenderSummaries(context.Background(), sums)
		if err != nil {
			b.Fatal(err)
		}
		tokens = len(out) / 4
	}
	b.ReportMetric(float64(tokens), "summary-tokens")
}
