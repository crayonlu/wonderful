package wfoutput

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Shape normalizes and, when needed, spills one tool output. The input must
// already be redacted: the spill file is a durable copy of it.
func (s *Service) Shape(ctx context.Context, tool, text string) Shaped {
	// Model text must always be valid UTF-8; spill keeps the same sanitized
	// bytes so recall can never return an invalid rune either.
	text = strings.ToValidUTF8(text, "\uFFFD")
	cleaned, notes := denoise(text, s.cfg.DenoiseMinBytes)
	if !s.needsShape(cleaned) {
		return Shaped{ModelText: cleaned, Notes: notes}
	}
	ref, err := s.spill(text)
	if err != nil {
		notes = append(notes, Note{Kind: NoteSpillFailed})
		return Shaped{ModelText: s.view(tool, cleaned, nil, err), Notes: notes}
	}
	notes = append(notes, Note{Kind: NoteSpilled, Count: ref.Bytes})
	return Shaped{ModelText: s.view(tool, cleaned, ref, nil), Spill: ref, Notes: notes}
}

// ShapeResult adapts Shape to the tool registry hook.
func (s *Service) ShapeResult(ctx context.Context, res *wfcore.ToolResult) *wfcore.ToolResult {
	if res == nil {
		return nil
	}
	shaped := s.Shape(ctx, string(res.Name), res.Content)
	res.Content = shaped.ModelText
	return res
}

func (s *Service) needsShape(text string) bool {
	return len(text) > s.cfg.MaxInlineBytes || lineCount(text) > s.cfg.MaxInlineLines
}

func (s *Service) view(tool, text string, ref *SpillRef, spillErr error) string {
	if len(text) > s.cfg.MaxInlineBytes {
		return s.byteView(tool, text, ref, spillErr)
	}
	return s.lineView(tool, text, ref, spillErr)
}

func (s *Service) byteView(tool, text string, ref *SpillRef, spillErr error) string {
	marker := s.marker(tool, len(text), "bytes", ref, spillErr)
	for i := 0; i < 4; i++ {
		budget := s.cfg.MaxInlineBytes - len(marker) - 4
		if budget < 0 {
			return cutPrefix(marker, s.cfg.MaxInlineBytes)
		}
		headBudget := s.cfg.HeadBytes
		if headBudget > budget {
			headBudget = budget
		}
		tailBudget := budget - headBudget
		head := cutPrefix(text, headBudget)
		tail := cutSuffix(text, tailBudget)
		omitted := len(text) - len(head) - len(tail)
		next := s.marker(tool, omitted, "bytes", ref, spillErr)
		if len(next) == len(marker) {
			return join(head, next, tail)
		}
		marker = next
	}
	return cutPrefix(text, s.cfg.MaxInlineBytes)
}

func (s *Service) lineView(tool, text string, ref *SpillRef, spillErr error) string {
	lines := strings.Split(text, "\n")
	headN := s.cfg.MaxInlineLines / 2
	tailN := s.cfg.MaxInlineLines - headN
	if headN+tailN >= len(lines) {
		return text
	}
	head := strings.Join(lines[:headN], "\n")
	tail := strings.Join(lines[len(lines)-tailN:], "\n")
	omitted := len(lines) - headN - tailN
	marker := s.marker(tool, omitted, "lines", ref, spillErr)
	out := join(head, marker, tail)
	if len(out) > s.cfg.MaxInlineBytes {
		return s.byteView(tool, text, ref, spillErr)
	}
	return out
}

func (s *Service) marker(tool string, omitted int, unit string, ref *SpillRef, spillErr error) string {
	if ref == nil {
		return fmt.Sprintf("[output truncated: %d %s omitted from %s; spill failed: %v]",
			omitted, unit, tool, spillErr)
	}
	return fmt.Sprintf(`[output truncated: %d %s omitted from %s; call recall with token %q; full output: %s]`,
		omitted, unit, tool, ref.Token, ref.AbsPath)
}

func join(head, marker, tail string) string {
	return head + "\n\n" + marker + "\n\n" + tail
}

func cutPrefix(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func cutSuffix(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}
