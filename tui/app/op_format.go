package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/crayonlu/wonderful/tui/reducer"
)

const (
	// maxOpLargeResult marks responses too large to format in full.
	maxOpLargeResult = 4096
	// maxOpSummaryBytes caps any formatted transcript entry produced by 0837.
	maxOpSummaryBytes = 512
	// maxOpSummaryLines prevents verbose op responses from flooding the transcript.
	maxOpSummaryLines = 12
)

// FormatOpResult renders one successful _com.wonderful/op/call response into a
// concise, bounded transcript entry (0837). It is a pure function: no state
// mutation, no panics, and no unbounded output.
func FormatOpResult(op string, args, result json.RawMessage) (reducer.EntryKind, string) {
	kind := reducer.EntryNotice
	if op == "context.compact" {
		kind = reducer.EntryCompaction
	}
	if len(result) > maxOpLargeResult {
		return kind, boundOpText(fmt.Sprintf("%s: ok (%d bytes response)", op, len(result)), maxOpSummaryBytes)
	}
	var text string
	switch op {
	case "context.compact":
		lines := opKeyValueLines(result, 4)
		text = "compacted context"
		if len(lines) > 0 {
			text += " · " + strings.Join(lines, " · ")
		}
	case "context.status", "usage.get", "cost.get", "doctor.run":
		lines := opKeyValueLines(result, maxOpSummaryLines)
		if len(lines) == 0 {
			text = op + ": ok"
		} else {
			text = strings.Join(lines, "\n")
		}
	case "skill.list", "mcp.list", "hooks.list", "model.list":
		text = formatOpList(result)
	case "model.set":
		text = "model set to " + opValueOrOK(result, args, "model", "id")
	case "effort.set":
		text = "effort set to " + opValueOrOK(result, args, "effort", "level")
	case "session.rename":
		text = "session renamed to " + opValueOrOK(result, args, "title", "name")
	case "plan.enter", "plan.view":
		text = formatPlanResult(op, result)
	default:
		text = formatGenericOpResult(op, result)
	}
	return kind, boundOpText(text, maxOpSummaryBytes)
}

func opValueOrOK(result, args json.RawMessage, keys ...string) string {
	if v := opStringField(result, keys...); v != "" {
		return v
	}
	if v := opStringField(args, keys...); v != "" {
		return v
	}
	return "ok"
}

func opStringField(raw json.RawMessage, keys ...string) string {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	for _, key := range keys {
		if s := scalarText(doc[key]); s != "" {
			return s
		}
	}
	return ""
}

func scalarText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	default:
		return ""
	}
}

// opKeyValueLines flattens a JSON object into at most maxLines "key: value" rows.
func opKeyValueLines(raw json.RawMessage, maxLines int) []string {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || len(doc) == 0 {
		return nil
	}
	var lines []string
	flattenOpMap(doc, "", 0, maxLines, &lines)
	return lines
}

func flattenOpMap(doc map[string]any, prefix string, depth int, maxLines int, out *[]string) {
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(*out) >= maxLines {
			return
		}
		label := k
		if prefix != "" {
			label = prefix + "." + k
		}
		v := doc[k]
		if s := scalarText(v); s != "" {
			*out = append(*out, label+": "+oneLineText(s))
			continue
		}
		switch nested := v.(type) {
		case map[string]any:
			if depth < 2 {
				flattenOpMap(nested, label, depth+1, maxLines, out)
			}
		case []any:
			if len(nested) > 0 {
				*out = append(*out, fmt.Sprintf("%s: %d item(s)", label, len(nested)))
			}
		}
	}
}

func opListItems(raw json.RawMessage) []string {
	var arr []any
	if json.Unmarshal(raw, &arr) == nil {
		return opItemsFromArray(arr)
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	for _, key := range []string{"result", "items", "skills", "servers", "hooks", "models", "entries", "list"} {
		if nested, ok := doc[key].([]any); ok {
			return opItemsFromArray(nested)
		}
	}
	return nil
}

func opItemsFromArray(arr []any) []string {
	var out []string
	for _, item := range arr {
		if s := scalarText(item); s != "" {
			out = append(out, oneLineText(s))
			continue
		}
		if doc, ok := item.(map[string]any); ok {
			label := ""
			for _, k := range []string{"name", "id", "title", "path", "command", "model"} {
				if s := scalarText(doc[k]); s != "" {
					label = oneLineText(s)
					break
				}
			}
			if label == "" {
				b, err := json.Marshal(doc)
				if err == nil {
					label = oneLineText(string(b))
				}
			}
			if label != "" {
				out = append(out, label)
			}
		}
	}
	return out
}

func formatOpList(result json.RawMessage) string {
	items := opListItems(result)
	if len(items) == 0 {
		return "none configured"
	}
	visible := items
	if len(visible) > maxOpSummaryLines {
		visible = visible[:maxOpSummaryLines]
	}
	lines := make([]string, 0, len(visible))
	for _, item := range visible {
		lines = append(lines, "· "+item)
	}
	if len(items) > len(visible) {
		lines = append(lines, fmt.Sprintf("… +%d more", len(items)-len(visible)))
	}
	return strings.Join(lines, "\n")
}

func formatPlanResult(op string, result json.RawMessage) string {
	if steps := opListItems(result); len(steps) > 0 {
		lines := make([]string, 0, minInt(len(steps), maxOpSummaryLines))
		for i, s := range steps {
			if i >= maxOpSummaryLines {
				break
			}
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, s))
		}
		return strings.Join(lines, "\n")
	}
	if lines := opKeyValueLines(result, maxOpSummaryLines); len(lines) > 0 {
		return strings.Join(lines, "\n")
	}
	if op == "plan.view" {
		return "plan: no active plan"
	}
	return "plan mode entered"
}

func formatGenericOpResult(op string, result json.RawMessage) string {
	var v any
	if json.Unmarshal(result, &v) == nil {
		if s := scalarText(v); s != "" {
			return oneLineText(s)
		}
	}
	if lines := opKeyValueLines(result, maxOpSummaryLines); len(lines) > 0 {
		return strings.Join(lines, "\n")
	}
	if items := opListItems(result); len(items) > 0 {
		return formatOpList(result)
	}
	return op + ": ok"
}

func boundOpText(s string, maxBytes int) string {
	if maxBytes < 4 {
		maxBytes = 4
	}
	lines := strings.Split(s, "\n")
	if len(lines) > maxOpSummaryLines {
		lines = lines[:maxOpSummaryLines]
		lines = append(lines, "…")
	}
	s = strings.Join(lines, "\n")
	if len(s) <= maxBytes {
		return s
	}
	cut := s[:maxBytes-1]
	for len(cut) > 0 && !utf8Start(cut[len(cut)-1]) {
		cut = cut[:len(cut)-1]
	}
	return cut + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// applyOpState synchronises the local roster with confirmed mutating ops so the
// status bar and session header refresh immediately (0837 AC-3).
func (m *Model) applyOpState(sid, op string, args, result json.RawMessage) {
	if sid == "" {
		return
	}
	if op == "effort.set" {
		if v := opValueOrOK(result, args, "effort", "level"); v != "ok" {
			m.effort = v
		}
		return
	}
	row, ok := m.state.Roster[sid]
	if !ok {
		if op != "model.set" || m.state.Sessions[sid] == nil {
			return
		}
		row.SessionID = sid
	}
	switch op {
	case "model.set":
		if v := opValueOrOK(result, args, "model", "id"); v != "ok" {
			row.ModelID = v
		}
	case "session.rename":
		if v := opValueOrOK(result, args, "title", "name"); v != "ok" {
			row.Title = v
		}
	default:
		return
	}
	m.reduce(reducer.RosterChangedMsg{Upserts: []reducer.RosterRow{row}})
}
