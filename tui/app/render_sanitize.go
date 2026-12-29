package app

import (
	"regexp"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

var reHeadingHash = regexp.MustCompile(`^#{1,6}[ \t]+`)

// stripHarnessUserText removes injected harness context, reminders and any
// immediately following ## Skills block from a user entry (0848).
func stripHarnessUserText(s string) string {
	return textutil.StripHarnessUserText(s)
}

// plainMarkdown strips Markdown heading hashes, bold (**) and inline code (`)
// markers while preserving list markers and plain text.
func plainMarkdown(s string) string {
	if s == "" {
		return ""
	}
	return styleInline(theme.Theme{}, reHeadingHash.ReplaceAllString(s, ""))
}
