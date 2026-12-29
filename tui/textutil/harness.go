package textutil

import (
	"regexp"
	"strings"
)

var (
	reHarnessTag    = regexp.MustCompile(`<(runtime-context|system-reminder)>`)
	reSkillsHeading = regexp.MustCompile(`(?m)^## Skills[ \t]*$`)
)

// StripHarnessUserText removes harness-injected user blocks
// (<runtime-context>, <system-reminder>) and a ## Skills block immediately
// following them, or a full injected Skills summary template. A user's own
// "## Skills" heading without the template or a preceding harness tag is kept.
func StripHarnessUserText(s string) string {
	if !strings.Contains(s, "<runtime-context>") &&
		!strings.Contains(s, "<system-reminder>") &&
		!strings.Contains(s, "## Skills") {
		return s
	}
	out := s
	for {
		loc := reHarnessTag.FindStringIndex(out)
		if loc == nil {
			break
		}
		name := out[loc[0]+1 : loc[1]-1]
		closeTag := "</" + name + ">"
		end := len(out)
		if ci := strings.Index(out[loc[1]:], closeTag); ci >= 0 {
			end = loc[1] + ci + len(closeTag)
		}
		start := loc[0]
		trimmed := strings.TrimLeft(out[end:], " \t\r\n")
		out = out[:start] + trimmed
		if strings.HasPrefix(trimmed, "## Skills") {
			out = dropSkillsSection(out, start)
		}
	}
	if strings.Contains(out, "Call `load_skill`") {
		if loc := reSkillsHeading.FindStringIndex(out); loc != nil {
			out = dropSkillsSection(out, loc[0])
		}
	}
	return strings.TrimSpace(out)
}

// dropSkillsSection removes a "## Skills" heading through the end of its
// section (the next "## " heading or end of text).
func dropSkillsSection(s string, at int) string {
	rest := s[at:]
	end := len(rest)
	if idx := strings.Index(rest, "\n## "); idx >= 0 {
		end = idx
	}
	return s[:at] + s[at+end:]
}
