package wftool

import (
	"encoding/json"
	"fmt"
	"strings"
)

func formatSchemaError(name string, schema, args json.RawMessage, err error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "invalid arguments for %s: %s", name, compactSchemaError(err))
	if keys := schemaPropertyNames(schema); len(keys) > 0 {
		fmt.Fprintf(&b, ". Expected fields: %s", strings.Join(keys, ", "))
	}
	if missing := missingRequired(schema, args); len(missing) > 0 {
		fmt.Fprintf(&b, ". Missing: %s", strings.Join(missing, ", "))
	}
	b.WriteString(". Re-issue the call with those field names.")
	return b.String()
}

func missingRequired(schema, args json.RawMessage) []string {
	var doc struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(schema, &doc); err != nil || len(doc.Required) == 0 {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(args, &obj); err != nil {
		return doc.Required
	}
	var missing []string
	for _, k := range doc.Required {
		if _, ok := obj[k]; !ok {
			missing = append(missing, k)
		}
	}
	return missing
}

// enrichToolError adds a one-step recovery hint to terse tool failures so the
// model can correct the next call without guessing.
func enrichToolError(name, content string) string {
	lower := strings.ToLower(content)
	hint := toolErrorHint(name, lower)
	if hint == "" {
		return content
	}
	if strings.Contains(lower, strings.ToLower(hint)) {
		return content
	}
	return strings.TrimRight(content, "\n") + "\nHint: " + hint
}

func toolErrorHint(name, lower string) string {
	switch {
	case strings.Contains(lower, "oldtext not found") || strings.Contains(lower, "old_string") && strings.Contains(lower, "not found"):
		return "re-read the file and copy the exact text to replace. Do not include the line-number prefix from read output (the leading digits and →)."
	case strings.Contains(lower, "matched") && strings.Contains(lower, "times"):
		return "include more surrounding lines so the match is unique, or set replaceAll/replace_all to change every occurrence."
	case strings.Contains(lower, "file not found") || strings.Contains(lower, "no such file"):
		return "check the path with list_dir or glob. Paths are relative to the workspace root unless absolute."
	case strings.Contains(lower, "is a directory"):
		return "this path is a directory; use list_dir to inspect it, or pass a file path."
	case strings.Contains(lower, "offset") && strings.Contains(lower, "beyond"):
		return "the offset is past the end of the file; re-read from offset=1 or use a smaller offset."
	case strings.Contains(lower, "outside workspace") || strings.Contains(lower, "outside the workspace"):
		return "use a path inside the workspace."
	case strings.Contains(lower, "deadline exceeded") || strings.Contains(lower, "timed out"):
		return "the tool timed out; retry with a narrower path, pattern, or limit."
	case strings.Contains(lower, "permission denied"):
		return "the path is not readable or writable; choose a workspace file you can access."
	}
	switch name {
	case "edit":
		if strings.Contains(lower, "not found") {
			return "re-read the file and copy the exact text to replace, without line-number prefixes."
		}
	case "read", "write":
		if strings.Contains(lower, "not found") {
			return "check the path with list_dir or glob."
		}
	}
	return ""
}

func enrichEmptyResult(name, content string) string {
	if strings.TrimSpace(content) != "" {
		return content
	}
	switch name {
	case "grep", "glob", "filename_search":
		return "(no matches)"
	case "list_dir":
		return "(empty directory, or the path does not exist; check it with glob or list_dir on the parent)"
	case "read":
		return "(file is empty)"
	default:
		return content
	}
}
