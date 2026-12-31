package planreview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

var optionLabels = []string{"Approve", "Request changes", "Quit plan mode"}

func wrap(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		if raw == "" {
			out = append(out, "")
			continue
		}
		for _, l := range strings.Split(ansi.Hardwrap(raw, width, true), "\n") {
			out = append(out, l)
		}
	}
	return out
}

// ReviewSections exposes the three actions separately from preview and comment
// text so a checklist in the plan cannot be mistaken for a decision.
func ReviewSections(m PlanReviewModalModel, width int) (header string, preview, options []string, comment string) {
	hasPlan := HasPlan(m.PlanText)
	body := m.PlanText
	if !hasPlan {
		body = EmptyPlanPlaceholder
	}
	header = textutil.Truncate("Plan review — "+StatusLabel(hasPlan), width)
	preview = wrap(body, width)
	for i, label := range optionLabels {
		marker := "  "
		if i == m.Selected && m.Focus == FocusPlanPrompt {
			marker = "▌ "
		}
		options = append(options, textutil.Truncate(marker+itoa(i+1)+". "+label, width))
	}
	if m.Focus == FocusPlanComment {
		comment = "Comment: " + m.CommentDraft + "▌"
	} else if m.Hint != "" {
		comment = m.Hint
	}
	return header, preview, options, comment
}

// RenderPlanReview renders a standalone preview with decision rows and footer.
func RenderPlanReview(m PlanReviewModalModel, width, height int, th theme.Theme) string {
	_ = th
	width, height = max(width, 1), max(height, 1)
	header, preview, options, comment := ReviewSections(m, width)
	lines := []string{header, ""}
	preview = preview[min(max(m.Scroll, 0), len(preview)):]
	for i := range max(0, height-8) {
		line := ""
		if i < len(preview) {
			line = preview[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, "")
	lines = append(lines, options...)
	lines = append(lines, textutil.Truncate(comment, width))
	lines = append(lines, textutil.Truncate("Tab focus · Enter confirm · Esc back", width))

	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Pad(textutil.Truncate(lines[i], width), width)
	}
	return strings.Join(lines, "\n")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
