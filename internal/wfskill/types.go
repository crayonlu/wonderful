// Package wfskill implements skills.md (issue 0206): SKILL.md discovery and
// progressive disclosure.
//
// Only a summary (name, description, when, path, digest) enters the prompt,
// and it does so as a Dynamic segment, so the frozen prefix from 0205 never
// changes when the skill set changes. The full body is read on demand.
package wfskill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprompt"
)

// PluginID is the built-in skills plugin id.
const PluginID wfcore.PluginID = "skills.md"

// ToolName is the model-facing on-demand loader.
const ToolName = "load_skill"

// Origin says where a skill was discovered.
type Origin string

const (
	OriginBuiltin Origin = "builtin"
	OriginUser    Origin = "user"
	OriginProject Origin = "project"
)

// Rank gives the override order: higher wins.
func (o Origin) Rank() int {
	switch o {
	case OriginBuiltin:
		return 0
	case OriginUser:
		return 1
	default:
		return 2
	}
}

// SkillFrontmatter is the YAML header of a SKILL.md file.
type SkillFrontmatter struct {
	Name         string   `yaml:"name"`
	Description  string   `yaml:"description"`
	When         string   `yaml:"when"`
	AllowedTools []string `yaml:"allowed_tools"`
}

// SkillSummary is the routing-only view of one skill.
type SkillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	When        string `json:"when"`
	Path        string `json:"path"`
	Origin      Origin `json:"origin"`
	Sha256      string `json:"sha256"`
}

// SkillBody is a loaded skill: the summary plus its markdown instructions.
type SkillBody struct {
	Summary  SkillSummary `json:"summary"`
	Markdown string       `json:"markdown"`
}

// Source is the skill store. It is goroutine-safe.
type Source interface {
	Discover(ctx context.Context) ([]SkillSummary, error)
	Load(ctx context.Context, name string) (SkillBody, error)
	RenderSummaries(ctx context.Context, skills []SkillSummary) (string, error)
}

// ToolResult is the JSON the `load_skill` tool returns.
type ToolResult struct {
	Name      string   `json:"name"`
	Loaded    bool     `json:"loaded"`
	Sha256    string   `json:"sha256"`
	Markdown  string   `json:"markdown"`
	Available []string `json:"available,omitempty"`
}

// Error is what the tool reports to the model.
func (r ToolResult) Error() string {
	b, _ := json.Marshal(r)
	return string(b)
}

// sha256Hex returns the hex digest of the raw SKILL.md bytes.
func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// BudgetError is how the store reports an overflow to the prompt factory.
type BudgetError struct {
	Detail string
}

func (e *BudgetError) Error() string { return "WF4105: " + e.Detail }

// PromptFactory adapts a Source to the 0205 factory seam.
func PromptFactory(src Source) wfprompt.Factory {
	return &skillFactory{src: src}
}

type skillFactory struct{ src Source }

func (f *skillFactory) Name() string       { return "skills" }
func (f *skillFactory) Order() uint16      { return 1020 }
func (f *skillFactory) Dynamic() bool      { return true }
func (f *skillFactory) Required() []string { return nil }

func (f *skillFactory) Build(ctx context.Context, cx *wfprompt.Context) ([]wfprompt.Segment, error) {
	if f.src == nil {
		return nil, nil
	}
	skills, err := f.src.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if len(skills) == 0 {
		return nil, nil
	}
	text, err := f.src.RenderSummaries(ctx, skills)
	if err != nil {
		return nil, err
	}
	return []wfprompt.Segment{{
		Name: "skills", Kind: wfprompt.KindDynamic, Order: 1020, Dynamic: true, Text: text,
	}}, nil
}
