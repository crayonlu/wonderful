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

// RenderPlanReview renders the modal as exactly height lines of at most width
// columns: a status header, the plan body (placeholder when empty), the three
// option rows, an optional comment row and a footer hint.
func RenderPlanReview(m PlanReviewModalModel, width, height int, th theme.Theme) string {
	_ = th
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	hasPlan := HasPlan(m.PlanText)
	body := m.PlanText
	if !hasPlan {
		body = EmptyPlanPlaceholder
	}
	bodyLines := wrap(body, width)
	start := m.Scroll
	if start < 0 {
		start = 0
	}
	if start > len(bodyLines) {
		start = len(bodyLines)
	}
	bodyLines = bodyLines[start:]

	var lines []string
	lines = append(lines, textutil.Truncate("Plan review — "+StatusLabel(hasPlan), width))
	lines = append(lines, "")
	bodyHeight := height - 8
	if bodyHeight < 0 {
		bodyHeight = 0
	}
	for i := 0; i < bodyHeight; i++ {
		if i < len(bodyLines) {
			lines = append(lines, bodyLines[i])
		} else {
			lines = append(lines, "")
		}
	}
	lines = append(lines, "")
	for i, label := range optionLabels {
		marker := "  "
		if i == m.Selected && m.Focus == FocusPlanPrompt {
			marker = "▌ "
		}
		lines = append(lines, textutil.Truncate(marker+itoa(i+1)+". "+label, width))
	}
	comment := ""
	if m.Focus == FocusPlanComment {
		comment = "Comment: " + m.CommentDraft + "▌"
	} else if m.Hint != "" {
		comment = m.Hint
	}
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
