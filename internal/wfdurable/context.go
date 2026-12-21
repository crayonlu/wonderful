package wfdurable

import (
	"fmt"
	"sort"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Context derives the exact provider messages from the committed entries of one
// conversation. Tool results are moved directly after their call in call order;
// a call without a result gets a synthesized error result, so a crash at any
// point still yields a valid request.
func (s *Session) Context(conv ConversationID) ([]message.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var flat []message.Message
	for _, e := range s.orderedEntries(conv) {
		switch e.Kind {
		case KindReset:
			flat = nil
		case KindSystem, KindCompaction:
			// Compaction head handling lands with 0202; until then the entry's
			// model messages are the authoritative contribution.
			flat = append(flat, e.Model...)
		default:
			flat = append(flat, e.Model...)
		}
	}
	return Normalize(flat)
}

// Normalize makes a message list valid for a provider request: each assistant's
// tool calls are immediately followed by their results in call order, and a
// missing result is synthesized as an error.
func Normalize(in []message.Message) ([]message.Message, error) {
	results := map[message.ToolCallID]message.ItemToolResult{}
	known := map[message.ToolCallID]bool{}
	for _, it := range in {
		switch v := it.(type) {
		case message.ItemToolCall:
			if known[v.ID] {
				return nil, wfErr(wfcore.WF4002, "duplicate_tool_call", string(v.ID))
			}
			known[v.ID] = true
		case message.ItemToolResult:
			if _, dup := results[v.ID]; dup {
				return nil, wfErr(wfcore.WF4002, "duplicate_tool_result", string(v.ID))
			}
			results[v.ID] = v
		}
	}
	emitted := map[message.ToolCallID]bool{}
	out := make([]message.Message, 0, len(in))
	for i := 0; i < len(in); i++ {
		switch it := in[i].(type) {
		case message.ItemAssistant:
			out = append(out, it)
			var calls []message.ItemToolCall
			for i+1 < len(in) {
				c, ok := in[i+1].(message.ItemToolCall)
				if !ok {
					break
				}
				calls = append(calls, c)
				i++
			}
			for _, c := range calls {
				emitted[c.ID] = true
				out = append(out, c)
				if r, ok := results[c.ID]; ok {
					out = append(out, r)
				} else {
					out = append(out, message.ItemToolResult{
						ID: c.ID, IsError: true, Gen: c.Gen,
						Content: []message.Content{{Type: "text", Text: "tool call interrupted before a result was recorded"}},
					})
				}
			}
		case message.ItemToolCall:
			if emitted[it.ID] {
				continue
			}
			emitted[it.ID] = true
			out = append(out, it)
			if r, ok := results[it.ID]; ok {
				out = append(out, r)
			} else {
				out = append(out, message.ItemToolResult{
					ID: it.ID, IsError: true, Gen: it.Gen,
					Content: []message.Content{{Type: "text", Text: "tool call interrupted before a result was recorded"}},
				})
			}
		case message.ItemToolResult:
			if emitted[it.ID] {
				continue
			}
			if !known[it.ID] {
				return nil, wfErr(wfcore.WF4002, "orphan_tool_result", string(it.ID))
			}
			emitted[it.ID] = true
			out = append(out, it)
		default:
			out = append(out, it)
		}
	}
	return out, nil
}

func (s *Session) orderedEntries(conv ConversationID) []Entry {
	out := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		if e.Conversation == conv {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

func wfErr(code wfcore.WFCode, op, msg string) error {
	return &wfcore.WFError{Code: code, Op: op, Msg: fmt.Sprintf("%s: %s", op, msg)}
}
