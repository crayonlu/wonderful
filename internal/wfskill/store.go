package wfskill

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprompt"
)

// Store is the skills.md source. It is goroutine-safe.
type Store struct {
	cfg Config
	cwd string

	mu    sync.RWMutex
	cache map[string][]SkillSummary
}

// Open builds a store rooted at cwd (defaults to the process working dir).
func Open(cfg Config, cwd string) *Store {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	return &Store{cfg: cfg.withDefaults(), cwd: cwd, cache: map[string][]SkillSummary{}}
}

// Cwd is the directory discovery is rooted at.
func (s *Store) Cwd() string { return s.cwd }

// Discover lists every visible skill, builtin < user < project.
func (s *Store) Discover(ctx context.Context) ([]SkillSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.discoverKey()
	if sums, ok := s.cache[key]; ok {
		return sums, nil
	}
	sums, errs := s.discoverAll()
	if len(errs) > 0 {
		return nil, errs[0]
	}
	s.cache[key] = sums
	return sums, nil
}

// Load returns one skill's body, verifying the digest.
func (s *Store) Load(ctx context.Context, name string) (SkillBody, error) {
	sums, err := s.Discover(ctx)
	if err != nil {
		return SkillBody{}, err
	}
	for _, sum := range sums {
		if sum.Name != name {
			continue
		}
		raw, err := readSkill(sum)
		if err != nil {
			return SkillBody{}, err
		}
		if sha256Hex(raw) != sum.Sha256 {
			return SkillBody{}, &wfcore.WFError{Code: wfcore.WF4104, Op: "skill_digest",
				Msg: "skill " + name + " changed on disk since discovery"}
		}
		_, body, _, err := ParseSkill(raw)
		if err != nil {
			return SkillBody{}, err
		}
		return SkillBody{Summary: sum, Markdown: body}, nil
	}
	return SkillBody{}, skillErrf("unknown skill %q", name)
}

// readSkill returns the raw bytes of a skill, builtin or file.
func readSkill(sum SkillSummary) ([]byte, error) {
	if name, ok := strings.CutPrefix(sum.Path, "builtin://"); ok {
		for _, b := range builtins {
			if b.Name == name {
				return []byte(skillRaw(b.Name, b.Description, b.When, b.Body)), nil
			}
		}
		return nil, skillErrf("unknown builtin skill %q", name)
	}
	raw, err := os.ReadFile(sum.Path)
	if err != nil {
		return nil, skillErrf("cannot read skill %s: %v", sum.Path, err)
	}
	return raw, nil
}

// Available lists skill names (used by the tool's error path).
func (s *Store) Available(ctx context.Context) []string {
	sums, err := s.Discover(ctx)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(sums))
	for _, sum := range sums {
		out = append(out, sum.Name)
	}
	return out
}

// RenderSummaries renders the routing-only block under its budget. It never
// returns a half-rendered block.
func (s *Store) RenderSummaries(ctx context.Context, skills []SkillSummary) (string, error) {
	if len(skills) > s.cfg.MaxSummaries {
		return "", &wfcore.WFError{Code: wfcore.WF4105, Op: "skill_budget",
			Msg: fmt.Sprintf("%d skills exceed the budget of %d", len(skills), s.cfg.MaxSummaries)}
	}
	tmpl, err := s.summaryTemplate()
	if err != nil {
		return "", err
	}
	sorted := append([]SkillSummary(nil), skills...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	var entries strings.Builder
	for _, sk := range sorted {
		fmt.Fprintf(&entries, "- **%s** — %s\n  when: %s\n  path: %s\n",
			sk.Name, sk.Description, sk.When, sk.Path)
	}
	block := "## Skills\n\nCall `load_skill` when a skill's `when` matches the task.\n\n" + entries.String()
	text, err := wfprompt.Render(tmpl, &wfprompt.Context{Vars: map[string]string{
		"WF_SKILLS": block,
		// Declared for override validation; expanded by the segments that own them.
		"WF_SESSION_HINT": "",
		"WF_TOOL_SCHEMAS": "",
	}})
	if err != nil {
		return "", err
	}
	text = strings.TrimRight(text, "\n")
	if tokens := len(text) / 4; tokens > s.cfg.MaxSummaryTokens {
		return "", &wfcore.WFError{Code: wfcore.WF4105, Op: "skill_budget",
			Msg: fmt.Sprintf("summaries need ~%d tokens, budget is %d", tokens, s.cfg.MaxSummaryTokens)}
	}
	return text, nil
}

// summaryTemplate validates the configured template's required placeholders.
func (s *Store) summaryTemplate() (string, error) {
	tmpl := s.cfg.SummaryTemplate
	overridden := tmpl != "" || s.cfg.SummaryTemplateFile != ""
	if s.cfg.SummaryTemplateFile != "" {
		b, err := os.ReadFile(s.cfg.SummaryTemplateFile)
		if err != nil {
			return "", &wfcore.WFError{Code: wfcore.WF4106, Op: "template_file",
				Msg: fmt.Sprintf("cannot read summary template %s: %v", s.cfg.SummaryTemplateFile, err)}
		}
		tmpl = string(b)
	}
	if tmpl == "" {
		tmpl = defaultSummaryTemplate
	}
	if overridden {
		if missing := wfprompt.MissingRequired(tmpl, normalizePlaceholders(s.cfg.RequiredPlaceholders)); len(missing) > 0 {
			return "", &wfcore.WFError{Code: wfcore.WF4106, Op: "required_placeholders",
				Msg: fmt.Sprintf("summary template must keep %v", missing)}
		}
	}
	return tmpl, nil
}

// normalizePlaceholders accepts both `WF_X` and `{{WF_X}}` spellings.
func normalizePlaceholders(in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		p = strings.TrimPrefix(p, "{{")
		p = strings.TrimSuffix(p, "}}")
		out = append(out, p)
	}
	return out
}

const defaultSummaryTemplate = "{{WF_SKILLS}}"

// Tool is the model-facing `load_skill` tool.
type Tool struct{ S *Store }

func (Tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","description":"Skill name from the skills summary"}},"required":["name"]}`)
}
func (Tool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelUnsafe }
func (Tool) RequiresCapability() wfcore.CapabilityMask            { return 0 }
func (Tool) IsReadOnly() bool                                     { return true }
func (Tool) RequiresUserInteraction() bool                        { return false }

func (t Tool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return &wfcore.ToolResult{Content: "WF3001: bad args", IsError: true}, nil
	}
	body, err := t.S.Load(ctx, req.Name)
	if err != nil {
		return &wfcore.ToolResult{
			Content: req.Name + " is not available; known skills: " +
				strings.Join(t.S.Available(ctx), ", "), IsError: true,
		}, nil
	}
	return &wfcore.ToolResult{Content: body.Markdown}, nil
}

func (Tool) Description() string { return "Load the full body of a skill by name. Input: name." }
