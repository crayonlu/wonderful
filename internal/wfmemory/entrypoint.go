package wfmemory

import (
	"fmt"
	"strings"
	"time"
)

// truncateEntrypoint enforces the prompt budget: first by lines, then by bytes,
// cutting on a line boundary and leaving an explicit marker.
func truncateEntrypoint(content string, maxLines, maxBytes int) (string, bool) {
	truncated := false
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	out := strings.Join(lines, "\n")
	if maxBytes > 0 && len(out) > maxBytes {
		cut := out[:maxBytes]
		if i := strings.LastIndexByte(cut, '\n'); i > 0 {
			cut = cut[:i]
		}
		out = cut
		truncated = true
	}
	if truncated {
		out += fmt.Sprintf("\n[truncated: %d bytes]", len(content))
	}
	return out, truncated
}

// indexLine renders one MEMORY.md entry.
func indexLine(title, slug, summary string) string {
	if summary != "" {
		return fmt.Sprintf("- [%s](topics/%s.md) — %s", title, slug, summary)
	}
	return fmt.Sprintf("- [%s](topics/%s.md)", title, slug)
}

// titleOf derives a short title from the first line of text.
func titleOf(text, fallback string) string {
	line := text
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(strings.TrimLeft(line, "# "))
	if line == "" {
		line = fallback
	}
	if len(line) > 80 {
		line = strings.TrimSpace(line[:80])
	}
	return line
}

// summaryOf is the one-line description after the link.
func summaryOf(text string) string {
	rest := text
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[i+1:]
	}
	rest = strings.TrimSpace(strings.ReplaceAll(rest, "\n", " "))
	if len(rest) > 120 {
		rest = rest[:120] + "…"
	}
	return rest
}

// topicDoc renders a topic file.
func topicDoc(title, text string) string {
	return "# " + title + "\n\n" + strings.TrimSpace(text) + "\n"
}

// mergeAccepted applies an accepted proposal to MEMORY.md and topics/.
// It returns the new MEMORY.md and the topic file content (empty for delete).
func mergeAccepted(index, title, slug, text string, action Action, now time.Time) (newIndex, topic string) {
	lines := strings.Split(strings.TrimRight(index, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	link := "topics/" + slug + ".md"
	switch action {
	case ActionDelete:
		for i, l := range lines {
			if strings.Contains(l, "("+link+")") {
				lines[i] = strikeLine(l, now) + " (deleted " + now.Format("2006-01-02") + ")"
			}
		}
		return strings.Join(lines, "\n"), ""
	case ActionUpdate:
		for i, l := range lines {
			if strings.Contains(l, "("+link+")") {
				lines[i] = "~~" + l + "~~ (superseded " + now.Format("2006-01-02") + ")"
			}
		}
		lines = append(lines, indexLine(title, slug, summaryOf(text)))
		return strings.Join(lines, "\n"), topicDoc(title, text)
	default:
		for _, l := range lines {
			if strings.Contains(l, "("+link+")") {
				// Already indexed: rewrite the topic only.
				return strings.Join(lines, "\n"), topicDoc(title, text)
			}
		}
		lines = append(lines, indexLine(title, slug, summaryOf(text)))
		return strings.Join(lines, "\n"), topicDoc(title, text)
	}
}

func strikeLine(l string, now time.Time) string {
	return "~~" + strings.TrimPrefix(l, "- ") + "~~"
}
