package wftool

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"
)

// aliasToolArgs rewrites common model-emitted argument names onto the schema
// names the built-in tools actually declare. Models often send Claude/Cursor
// spellings (old_string, file_path) that additionalProperties:false would
// otherwise reject before the tool even runs.
func aliasToolArgs(name string, args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return args
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil || obj == nil {
		return args
	}
	changed := false
	switch name {
	case "read", "write", "edit", "grep", "glob":
		changed = renameKey(obj, "path", "file_path", "filepath", "filename", "file") || changed
	case "list_dir":
		changed = renameKey(obj, "path", "directory", "dir", "file_path", "filepath", "filename", "file") || changed
	}
	switch name {
	case "grep":
		changed = renameKey(obj, "pattern", "query", "regex") || changed
	case "glob":
		changed = renameKey(obj, "pattern", "glob", "glob_pattern") || changed
	case "edit":
		changed = normalizeEditArgs(obj) || changed
	}
	if !changed {
		return args
	}
	out, err := marshalNoEscapeHTML(obj)
	if err != nil {
		return args
	}
	return out
}

func normalizeEditArgs(obj map[string]json.RawMessage) bool {
	changed := renameKey(obj, "oldText", "old_string", "old_str", "old_text")
	if renameKey(obj, "newText", "new_string", "new_str", "new_text") {
		changed = true
	}
	if _, hasEdits := obj["edits"]; hasEdits {
		if normalizeEditItems(obj) {
			changed = true
		}
		return changed
	}
	// edit's schema only declares replaceAll inside edits[] items, not at top
	// level. Fold top-level oldText/newText + replaceAll/replace_all into one
	// edits[] item so the call validates and runs as intended.
	ra, hasRA, ok := singleReplaceAll(obj)
	if !ok || !hasRA {
		return changed
	}
	oldVal, hasOld := obj["oldText"]
	newVal, hasNew := obj["newText"]
	if !hasOld || !hasNew {
		return changed
	}
	item := map[string]json.RawMessage{
		"oldText":    oldVal,
		"newText":    newVal,
		"replaceAll": ra,
	}
	encoded, err := marshalNoEscapeHTML([]map[string]json.RawMessage{item})
	if err != nil {
		return changed
	}
	obj["edits"] = encoded
	delete(obj, "oldText")
	delete(obj, "newText")
	delete(obj, "replaceAll")
	delete(obj, "replace_all")
	return true
}

func singleReplaceAll(obj map[string]json.RawMessage) (json.RawMessage, bool, bool) {
	v1, ok1 := obj["replaceAll"]
	v2, ok2 := obj["replace_all"]
	switch {
	case ok1 && ok2:
		if !jsonEqual(v1, v2) {
			return nil, true, false
		}
		return v1, true, true
	case ok1:
		return v1, true, true
	case ok2:
		return v2, true, true
	default:
		return nil, false, true
	}
}

func normalizeEditItems(obj map[string]json.RawMessage) bool {
	var rawItems []json.RawMessage
	if err := json.Unmarshal(obj["edits"], &rawItems); err != nil {
		return false
	}
	itemsChanged := false
	for i, raw := range rawItems {
		var item map[string]json.RawMessage
		if err := json.Unmarshal(raw, &item); err != nil || item == nil {
			continue
		}
		c := renameKey(item, "oldText", "old_string", "old_str", "old_text")
		if renameKey(item, "newText", "new_string", "new_str", "new_text") {
			c = true
		}
		if renameKey(item, "replaceAll", "replace_all") {
			c = true
		}
		if !c {
			continue
		}
		encoded, err := marshalNoEscapeHTML(item)
		if err != nil {
			continue
		}
		rawItems[i] = encoded
		itemsChanged = true
	}
	if !itemsChanged {
		return false
	}
	encoded, err := marshalNoEscapeHTML(rawItems)
	if err != nil {
		return false
	}
	obj["edits"] = encoded
	return true
}

func renameKey(obj map[string]json.RawMessage, canon string, aliases ...string) bool {
	if cv, ok := obj[canon]; ok {
		// Canonical name already present: drop redundant aliases only when they
		// carry the same value so conflicting arguments are not silently lost.
		dropped := false
		for _, a := range aliases {
			if av, exists := obj[a]; exists && jsonEqual(cv, av) {
				delete(obj, a)
				dropped = true
			}
		}
		return dropped
	}
	var foundKey string
	var foundVal json.RawMessage
	for _, a := range aliases {
		av, ok := obj[a]
		if !ok {
			continue
		}
		if foundKey == "" {
			foundKey, foundVal = a, av
			continue
		}
		// Conflicting aliases: leave untouched so schema validation rejects the
		// ambiguous call rather than silently dropping one value.
		if !jsonEqual(foundVal, av) {
			return false
		}
	}
	if foundKey == "" {
		return false
	}
	obj[canon] = foundVal
	for _, a := range aliases {
		delete(obj, a)
	}
	return true
}

func jsonEqual(a, b json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b)) {
		return true
	}
	var va, vb any
	if err := decodeJSONNumber(a, &va); err != nil {
		return false
	}
	if err := decodeJSONNumber(b, &vb); err != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

func decodeJSONNumber(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

func marshalNoEscapeHTML(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func schemaPropertyNames(raw json.RawMessage) []string {
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	for _, n := range doc.Required {
		if !seen[n] {
			names = append(names, n)
			seen[n] = true
		}
	}
	var optional []string
	for n := range doc.Properties {
		if !seen[n] {
			optional = append(optional, n)
			seen[n] = true
		}
	}
	sort.Strings(optional)
	return append(names, optional...)
}

func compactSchemaError(err error) string {
	if err == nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(err.Error()), "\n")
	if len(lines) > 1 && strings.HasPrefix(lines[0], "jsonschema validation failed with ") {
		lines = lines[1:]
	}
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "- ")
		if line != "" {
			parts = append(parts, line)
		}
	}
	s := strings.Join(parts, "; ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return truncateRunes(s, 280)
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i] + "…"
		}
		n++
	}
	return s
}
