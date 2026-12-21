package wfoutput

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Recall reads a spilled output by token and re-shapes the result, so a recall
// can never blow the context by itself.
func (s *Service) Recall(ctx context.Context, req RecallReq) (string, error) {
	token := strings.TrimSpace(req.Token)
	if !tokenRe.MatchString(token) {
		return "", &wfcore.WFError{Code: wfcore.WF3901, Op: "unknown_token",
			Msg: fmt.Sprintf("invalid spill token %q", token)}
	}
	release, ok := s.acquire(token)
	if !ok {
		return "", &wfcore.WFError{Code: wfcore.WF3901, Op: "unknown_token",
			Msg: fmt.Sprintf("spill token %q is being cleaned up", token)}
	}
	defer release()
	data, err := s.readSpill(token)
	if err != nil {
		return "", err
	}
	var text string
	if req.Grep != nil {
		text, err = grepText(data, *req.Grep, req.IgnoreCase, req.MaxMatches)
	} else {
		text, err = sliceText(data, req.Offset, req.Limit, s.cfg)
	}
	if err != nil {
		return "", err
	}
	return s.Shape(ctx, "recall", text).ModelText, nil
}

func sliceText(data []byte, offset, limit int, cfg Config) (string, error) {
	if offset < 0 || offset > len(data) {
		return "", &wfcore.WFError{Code: wfcore.WF3903, Op: "offset_out_of_range",
			Msg: fmt.Sprintf("offset %d outside [0,%d]", offset, len(data))}
	}
	if limit <= 0 {
		limit = cfg.RecallDefaultLimit
	}
	if limit > cfg.RecallMaxLimit {
		limit = cfg.RecallMaxLimit
	}
	end := offset + limit
	if end > len(data) {
		end = len(data)
	}
	start := offset
	for start < end && !utf8.RuneStart(data[start]) {
		start++
	}
	for end > start && end < len(data) && !utf8.RuneStart(data[end]) {
		end--
	}
	return string(data[start:end]), nil
}

func grepText(data []byte, pattern string, ignoreCase bool, maxMatches int) (string, error) {
	expr := pattern
	if ignoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return "", &wfcore.WFError{Code: wfcore.WF3904, Op: "invalid_grep",
			Msg: err.Error()}
	}
	if maxMatches <= 0 {
		maxMatches = 200
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if re.MatchString(line) {
			out = append(out, line)
			if len(out) >= maxMatches {
				break
			}
		}
	}
	if len(out) == 0 {
		return "", nil
	}
	return strings.Join(out, "\n") + "\n", nil
}
