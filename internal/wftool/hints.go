package wftool

import (
	"encoding/json"
	"fmt"
	"strings"
)

func formatSchemaError(name string, schema, args json.RawMessage, err error) string {
	detail := compactSchemaError(err)
	var b strings.Builder
	fmt.Fprintf(&b, "invalid arguments for %s: %s", name, detail)
	if includeExpectedFields(detail) {
		if keys := schemaPropertyNames(schema); len(keys) > 0 {
			fmt.Fprintf(&b, ". Expected fields: %s", strings.Join(keys, ", "))
		}
	}
	if !strings.Contains(strings.ToLower(detail), "missing propert") {
		if missing := missingRequired(schema, args); len(missing) > 0 {
			fmt.Fprintf(&b, ". Missing: %s", strings.Join(missing, ", "))
		}
	}
	return b.String()
}

func includeExpectedFields(detail string) bool {
	if !strings.HasPrefix(detail, "at '") {
		return true
	}
	return strings.Contains(detail, "at '':")
}

func missingRequired(schema, args json.RawMessage) []string {
	var doc struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(schema, &doc); err != nil || len(doc.Required) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil || obj == nil {
		return nil
	}
	var missing []string
	for _, k := range doc.Required {
		if _, ok := obj[k]; !ok {
			missing = append(missing, k)
		}
	}
	return missing
}

// enrichToolError adds a concise one-step recovery hint to terse tool failures
// that do not already carry guidance.
func enrichToolError(name, content string) string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return content
	}
	lower := strings.ToLower(trimmed)
	if hasExistingHint(lower) || isRegistryError(lower) {
		return content
	}
	hint := toolErrorHint(name, lower)
	if hint == "" || strings.Contains(lower, strings.ToLower(hint)) {
		return content
	}
	return strings.TrimRight(content, "\n") + "\nHint: " + hint
}

func hasExistingHint(lower string) bool {
	return strings.Contains(lower, "(hint:") ||
		strings.HasPrefix(lower, "hint:") ||
		strings.Contains(lower, "\nhint:")
}

func isRegistryError(lower string) bool {
	for _, p := range []string{
		"invalid arguments for ",
		"unknown tool ",
		"denied: ",
		"canceled before execution",
		"argument repair failed: ",
		"tool panic: ",
	} {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	for _, code := range []string{"wf3001", "wf3002", "wf6001", "wf6403"} {
		if strings.Contains(lower, code) {
			return true
		}
	}
	return false
}

func toolErrorHint(name, lower string) string {
	switch name {
	case "read":
		return fsReadHint(lower)
	case "write":
		return fsWriteHint(lower)
	case "edit":
		return fsEditHint(lower)
	case "grep", "glob", "list_dir", "filename_search":
		return searchHint(name, lower)
	case "run_shell":
		return shellHint(lower)
	default:
		return ""
	}
}

func fsReadHint(lower string) string {
	switch {
	case strings.Contains(lower, "offset") && strings.Contains(lower, "beyond"):
		if strings.Contains(lower, "(0 lines)") {
			return "the file is empty (0 lines)."
		}
		return "offset is past EOF; retry with offset=1 or a smaller offset."
	case strings.Contains(lower, "is a directory"):
		return "path is a directory; use list_dir to inspect it, or pass a file path."
	case strings.Contains(lower, "outside workspace") || strings.Contains(lower, "outside the workspace"):
		return "use a path inside the workspace."
	case strings.Contains(lower, "file not found") || strings.Contains(lower, "no such file") || strings.Contains(lower, "not found"):
		return "check the path with list_dir or glob; paths are relative to the workspace root unless absolute."
	case strings.Contains(lower, "permission denied"):
		return "path is not readable; choose an accessible workspace file."
	case strings.Contains(lower, "deadline exceeded") || strings.Contains(lower, "timed out"):
		return "read timed out; retry with a smaller limit."
	}
	return ""
}

func fsWriteHint(lower string) string {
	switch {
	case strings.Contains(lower, "is a directory"):
		return "path is a directory; pass a file path."
	case strings.Contains(lower, "outside workspace") || strings.Contains(lower, "outside the workspace"):
		return "use a path inside the workspace."
	case strings.Contains(lower, "file not found") || strings.Contains(lower, "no such file") || strings.Contains(lower, "not found"):
		return "check the path with list_dir or glob; paths are relative to the workspace root unless absolute."
	case strings.Contains(lower, "permission denied"):
		return "path is not writable; choose an accessible workspace file."
	}
	return ""
}

func fsEditHint(lower string) string {
	switch {
	case strings.Contains(lower, "oldtext not found") || (strings.Contains(lower, "old_string") && strings.Contains(lower, "not found")):
		return "re-read the file and copy the exact text without line-number prefixes (leading digits and →)."
	case (strings.Contains(lower, "matched") && strings.Contains(lower, "times")) || strings.Contains(lower, "fuzzy match is ambiguous"):
		return "include more surrounding lines for a unique match, or use edits with replaceAll: true."
	case strings.Contains(lower, "is a directory"):
		return "path is a directory; pass a file path."
	case strings.Contains(lower, "outside workspace") || strings.Contains(lower, "outside the workspace"):
		return "use a path inside the workspace."
	case strings.Contains(lower, "file not found") || strings.Contains(lower, "no such file"):
		return "check the path with list_dir or glob; paths are relative to the workspace root unless absolute."
	case strings.Contains(lower, "permission denied"):
		return "path is not readable or writable; choose an accessible workspace file."
	case strings.Contains(lower, "not found"):
		return "re-read the file and copy the exact text without line-number prefixes."
	}
	return ""
}

func searchHint(name, lower string) string {
	switch {
	case strings.Contains(lower, "outside workspace") || strings.Contains(lower, "outside the workspace"):
		return "use a path inside the workspace."
	case strings.Contains(lower, "file not found") || strings.Contains(lower, "no such file"):
		return "check the path with list_dir or glob; paths are relative to the workspace root unless absolute."
	case strings.Contains(lower, "permission denied"):
		return "path is not readable; choose an accessible workspace path."
	case strings.Contains(lower, "deadline exceeded") || strings.Contains(lower, "timed out"):
		switch name {
		case "grep":
			return "grep timed out; retry with a narrower path, pattern, or head_limit."
		case "glob":
			return "glob timed out; retry with a narrower path, pattern, or limit."
		case "list_dir":
			return "list_dir timed out; retry with a narrower path or smaller limit."
		case "filename_search":
			return "filename_search timed out; retry with a more specific query or smaller limit."
		}
	}
	return ""
}

func shellHint(lower string) string {
	switch {
	case strings.Contains(lower, "wf3302") || strings.Contains(lower, "context deadline exceeded") || strings.HasPrefix(lower, "timed out after"):
		return "command timed out; narrow the command, raise timeout_s, or set background: true."
	case strings.Contains(lower, "wf3305") || (strings.Contains(lower, "cwd") && strings.Contains(lower, "outside workspace")):
		return "use a cwd inside the workspace."
	}
	return ""
}

func enrichEmptyResult(name, content string) string {
	switch name {
	case "grep", "glob":
		if content == "" {
			return "(no matches)"
		}
	case "filename_search":
		if content == "" || content == "\n" {
			return "(no matches)"
		}
	case "list_dir":
		if content == "" {
			return "(empty directory or path does not exist)"
		}
	case "read":
		if content == "" {
			return "(file is empty)"
		}
	}
	return content
}
