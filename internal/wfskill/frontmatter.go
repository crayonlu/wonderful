package wfskill

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const maxDescriptionChars = 1024

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ParseSkill splits frontmatter from the body, validates it and applies the
// documented fallbacks. `warnings` carries recoverable problems.
func ParseSkill(raw []byte) (fm SkillFrontmatter, body string, warnings []string, err error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return fm, "", nil, skillErr("WF4104", "SKILL.md must start with a frontmatter fence (---)")
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return fm, "", nil, skillErr("WF4104", "SKILL.md frontmatter is not closed with ---")
	}
	header := rest[:end]
	body = strings.TrimLeft(rest[end+len("\n---\n"):], "\n")

	if err = yaml.Unmarshal([]byte(header), &fm); err != nil {
		return fm, "", nil, skillErr("WF4104", "invalid frontmatter: "+err.Error())
	}
	if !namePattern.MatchString(fm.Name) {
		return fm, "", nil, skillErr("WF4104",
			fmt.Sprintf("skill name %q must match [a-z0-9][a-z0-9-]*", fm.Name))
	}
	switch {
	case fm.Description == "":
		fallback := firstParagraph(body)
		if fallback == "" {
			return fm, "", nil, skillErr("WF4104",
				fmt.Sprintf("skill %q has neither a description nor a body paragraph", fm.Name))
		}
		warnings = append(warnings, fmt.Sprintf("skill %q: description missing, taken from the body", fm.Name))
		fm.Description = truncate(fallback, maxDescriptionChars)
	case len(fm.Description) > maxDescriptionChars:
		warnings = append(warnings, fmt.Sprintf("skill %q: description truncated to %d chars", fm.Name, maxDescriptionChars))
		fm.Description = truncate(fm.Description, maxDescriptionChars)
	}
	if strings.TrimSpace(fm.When) == "" {
		return fm, "", warnings, skillErr("WF4104", fmt.Sprintf("skill %q is missing required field `when`", fm.Name))
	}
	return fm, body, warnings, nil
}

// firstParagraph returns the first non-empty paragraph of the body.
func firstParagraph(body string) string {
	for _, p := range strings.Split(body, "\n\n") {
		if t := strings.TrimSpace(p); t != "" {
			return t
		}
	}
	return ""
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

func skillErr(code, msg string) error {
	return &wfcore.WFError{Code: wfcore.WFCode(code), Op: "skill", Msg: msg}
}
