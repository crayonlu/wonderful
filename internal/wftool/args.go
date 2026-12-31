package wftool

import (
	"encoding/json"
	"strings"
)

// aliasToolArgs rewrites common model-emitted argument names onto the schema
// names the built-in tools actually declare. Models often send Claude/Cursor
// spellings (old_string, file_path) that additionalProperties:false would
// otherwise reject before the tool even runs.
func aliasToolArgs(name string, args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return args
	}
	var obj map[string]any
	if err := json.Unmarshal(args, &obj); err != nil || obj == nil {
		return args
	}
	changed := false
	switch name {
	case "read", "write", "edit", "list_dir", "grep", "glob":
		changed = renameKey(obj, "path", "file_path", "filepath", "filename", "file") || changed
	}
	switch name {
	case "list_dir":
		changed = renameKey(obj, "path", "directory", "dir") || changed
	case "grep":
		changed = renameKey(obj, "pattern", "query", "regex") || changed
	case "glob":
		changed = renameKey(obj, "pattern", "glob", "glob_pattern") || changed
	case "edit":
		changed = renameKey(obj, "oldText", "old_string", "old_str", "old_text") || changed
		changed = renameKey(obj, "newText", "new_string", "new_str", "new_text") || changed
		changed = renameKey(obj, "replaceAll", "replace_all") || changed
		if edits, ok := obj["edits"].([]any); ok {
			for _, item := range edits {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if renameKey(m, "oldText", "old_string", "old_str", "old_text") {
					changed = true
				}
				if renameKey(m, "newText", "new_string", "new_str", "new_text") {
					changed = true
				}
				if renameKey(m, "replaceAll", "replace_all") {
					changed = true
				}
			}
		}
	}
	if !changed {
		return args
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return args
	}
	return out
}

func renameKey(obj map[string]any, canon string, aliases ...string) bool {
	if _, ok := obj[canon]; ok {
		// Canonical name already present: drop leftover aliases so
		// additionalProperties:false does not reject the call.
		dropped := false
		for _, a := range aliases {
			if _, exists := obj[a]; exists {
				delete(obj, a)
				dropped = true
			}
		}
		return dropped
	}
	for _, a := range aliases {
		if v, ok := obj[a]; ok {
			obj[canon] = v
			delete(obj, a)
			for _, extra := range aliases {
				delete(obj, extra)
			}
			return true
		}
	}
	return false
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
	for n := range doc.Properties {
		if !seen[n] {
			names = append(names, n)
			seen[n] = true
		}
	}
	return names
}

func compactSchemaError(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	s = strings.ReplaceAll(s, "\n", "; ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	if len(s) > 280 {
		s = s[:280] + "…"
	}
	return s
}
