package wfcontext

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// SummaryOut is one summariser result.
type SummaryOut struct {
	Text  string
	Stop  message.StopReason
	Usage wfcore.Usage
}

// Summarizer produces a summary of a message prefix. It is the only step with
// I/O, and it must be cancellable.
type Summarizer interface {
	Summarize(ctx context.Context, msgs []message.Message, prev string) (SummaryOut, error)
}

// SummaryPrompt is the fixed Markdown skeleton the summary must follow.
const SummaryPrompt = `Summarise the conversation prefix below for a coding agent that will continue the task.
Write Markdown with exactly these sections:

## Goal
## Constraints
## Progress
## Key Decisions
## Next Steps
## Critical Context

Rules: keep file paths, commands and identifiers verbatim; list every open question; do not
invent facts; do not include tool output bodies, only their conclusions.`

// ProviderSummarizer asks the same provider for a summary on a separate request.
// The request never writes prompt cache and never retries: the ladder owns retry.
type ProviderSummarizer struct {
	P         wfcore.Provider
	Model     string
	MaxTokens int
	Timeout   time.Duration
}

// Summarize implements Summarizer.
func (s *ProviderSummarizer) Summarize(ctx context.Context, msgs []message.Message, prev string) (SummaryOut, error) {
	if s.P == nil {
		return SummaryOut{}, &wfcore.WFError{Code: wfcore.WF4203, Op: "no_provider", Msg: "compactor has no provider"}
	}
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	user := RenderTranscript(msgs)
	if strings.TrimSpace(user) == "" && prev == "" {
		return SummaryOut{}, &wfcore.WFError{Code: wfcore.WF4204, Op: "empty_prefix",
			Msg: "refusing to summarise an empty conversation prefix"}
	}
	if prev != "" {
		user = "Previous summary (older history, already compacted):\n" + prev + "\n\n---\n\n" + user
	}
	req := &wfcore.Request{
		Model:           s.Model,
		Messages:        []message.Message{message.ItemUser{ID: "summarize", Content: []message.Content{{Type: "text", Text: user}}}},
		System:          []byte(SummaryPrompt),
		MaxOutputTokens: s.MaxTokens,
	}
	stream, err := s.P.Stream(ctx, req)
	if err != nil {
		return SummaryOut{}, classifySummaryError(err)
	}
	var b strings.Builder
	var out SummaryOut
	for {
		d, ok, err := stream.Next()
		if err != nil {
			return SummaryOut{}, classifySummaryError(err)
		}
		if !ok {
			break
		}
		b.WriteString(d.Text)
		if d.FinishReason != "" {
			out.Stop = d.FinishReason
		}
		if d.Usage != nil {
			out.Usage = *d.Usage
		}
	}
	if out.Stop == message.StopLength {
		return out, &wfcore.WFError{Code: wfcore.WF4202, Op: "summary_truncated",
			Msg: "summary hit the output limit", Hint: "raise max_summary_tokens or lower tail_keep"}
	}
	if out.Stop != message.StopEndTurn && out.Stop != message.StopToolUse && out.Stop != "" {
		return out, &wfcore.WFError{Code: wfcore.WF4203, Op: "summary_bad_stop",
			Msg: "summary stopped with " + string(out.Stop)}
	}
	if strings.TrimSpace(b.String()) == "" {
		return out, &wfcore.WFError{Code: wfcore.WF4203, Op: "summary_empty", Msg: "summary was empty"}
	}
	out.Text = strings.TrimSpace(b.String())
	return out, nil
}

// classifySummaryError separates transient failures (retry) from deterministic
// ones (skip straight to the extractive level).
func classifySummaryError(err error) error {
	if err == nil {
		return nil
	}
	code := wfcore.CodeOf(err)
	if code == wfcore.WF2001 {
		return &wfcore.WFError{Code: wfcore.WF4203, Op: "summary_quota", Msg: err.Error(), Hint: "quota: do not retry"}
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "context") && (strings.Contains(lower, "length") || strings.Contains(lower, "too long") || strings.Contains(lower, "maximum")) {
		return &wfcore.WFError{Code: wfcore.WF4201, Op: "summary_input_too_long", Msg: err.Error()}
	}
	return err
}

// RenderTranscript flattens a message prefix into a compact transcript for the
// summariser, optionally trimming tool output bodies.
func RenderTranscript(msgs []message.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		switch v := m.(type) {
		case message.ItemUser:
			b.WriteString("USER: " + itemText(v) + "\n")
		case message.ItemAssistant:
			if t := itemText(v); t != "" {
				b.WriteString("ASSISTANT: " + t + "\n")
			}
		case message.ItemToolCall:
			b.WriteString("TOOL CALL " + v.Name + "(" + string(v.Arguments) + ")\n")
		case message.ItemToolResult:
			b.WriteString("TOOL RESULT " + string(v.ID) + ": " + itemText(v) + "\n")
		case message.ItemSummary:
			b.WriteString("SUMMARY: " + v.Text + "\n")
		}
	}
	return b.String()
}

// trimToolResults shortens tool bodies to head/tail lines, keeping errors whole.
func trimToolResults(msgs []message.Message, lines int) []message.Message {
	out := make([]message.Message, len(msgs))
	copy(out, msgs)
	for i, m := range out {
		r, ok := m.(message.ItemToolResult)
		if !ok || r.IsError || len(r.Content) == 0 {
			continue
		}
		text := itemText(r)
		parts := strings.Split(text, "\n")
		if len(parts) <= 2*lines {
			continue
		}
		head := strings.Join(parts[:lines], "\n")
		tail := strings.Join(parts[len(parts)-lines:], "\n")
		r.Content = []message.Content{{Type: "text", Text: fmt.Sprintf("%s\n[... %d lines elided ...]\n%s", head, len(parts)-2*lines, tail)}}
		out[i] = r
	}
	return out
}

// scaleToolResults shrinks every tool body to a fraction of its lines.
func scaleToolResults(msgs []message.Message, ratio float64) []message.Message {
	out := make([]message.Message, len(msgs))
	copy(out, msgs)
	for i, m := range out {
		r, ok := m.(message.ItemToolResult)
		if !ok || len(r.Content) == 0 {
			continue
		}
		text := itemText(r)
		keep := int(float64(len(text)) * ratio)
		if keep < 64 {
			keep = 64
		}
		if keep >= len(text) {
			continue
		}
		r.Content = []message.Content{{Type: "text", Text: text[:keep] + fmt.Sprintf("\n[... %d bytes elided ...]", len(text)-keep)}}
		out[i] = r
	}
	return out
}

// dropOldest removes a fraction of the oldest prefix messages, snapping to a
// user boundary so the transcript still starts at a turn.
func dropOldest(msgs []message.Message, fraction float64) []message.Message {
	if len(msgs) < 4 {
		return msgs
	}
	drop := int(float64(len(msgs)) * fraction)
	for drop < len(msgs)-1 {
		if _, ok := msgs[drop].(message.ItemUser); ok {
			break
		}
		drop++
	}
	if drop >= len(msgs)-1 {
		return msgs
	}
	return msgs[drop:]
}

// ExtractiveSummary builds a no-LLM summary: goals, files touched, recent
// errors. It is the level-5 fallback and never invents content.
func ExtractiveSummary(msgs []message.Message) string {
	var b strings.Builder
	b.WriteString("## Goal\n\n")
	for _, m := range msgs {
		if u, ok := m.(message.ItemUser); ok && u.ID != "runtime-state" {
			t := truncate(itemText(u), 500)
			b.WriteString(t + "\n\n")
			break
		}
	}
	b.WriteString("## Critical Context\n\n")
	files := touchedFiles(msgs)
	if len(files) > 0 {
		b.WriteString("Files changed: " + strings.Join(files, ", ") + "\n\n")
	}
	errs := recentErrors(msgs, 3)
	if len(errs) > 0 {
		b.WriteString("Recent failures:\n")
		for _, e := range errs {
			b.WriteString("- " + e + "\n")
		}
	}
	b.WriteString("\n## Progress\n\n")
	fmt.Fprintf(&b, "%d messages compacted without a model summary.\n", len(msgs))
	return strings.TrimSpace(b.String())
}

// touchedFiles lists paths written by tool calls.
func touchedFiles(msgs []message.Message) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range msgs {
		c, ok := m.(message.ItemToolCall)
		if !ok || (c.Name != "write" && c.Name != "edit") {
			continue
		}
		var args struct {
			Path string `json:"path"`
		}
		if err := jsonUnmarshal(c.Arguments, &args); err != nil || args.Path == "" || seen[args.Path] {
			continue
		}
		seen[args.Path] = true
		out = append(out, args.Path)
	}
	return out
}

// recentErrors returns the first line of the last n error results.
func recentErrors(msgs []message.Message, n int) []string {
	var out []string
	for i := len(msgs) - 1; i >= 0 && len(out) < n; i-- {
		r, ok := msgs[i].(message.ItemToolResult)
		if !ok || !r.IsError {
			continue
		}
		out = append([]string{truncate(itemText(r), 200)}, out...)
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
