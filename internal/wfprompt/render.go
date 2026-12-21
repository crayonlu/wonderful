package wfprompt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

var placeholder = regexp.MustCompile(`\{\{([A-Z][A-Z0-9_]*)\}\}`)

// Render expands {{WF_*}} placeholders. An unknown placeholder is a template
// error, never a silent empty string.
func Render(tmpl string, cx *Context) (string, error) {
	var missing []string
	out := placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		key := m[2 : len(m)-2]
		v, ok := cx.varValue(key)
		if !ok {
			missing = append(missing, key)
			return m
		}
		return v
	})
	if len(missing) > 0 {
		sort.Strings(missing)
		return "", &wfcore.WFError{Code: wfcore.WF4401, Op: "unknown_placeholder",
			Msg:  fmt.Sprintf("unknown template placeholder(s): %s", strings.Join(missing, ", ")),
			Hint: "only WF_* variables provided by the prompt context are allowed"}
	}
	return strings.TrimSpace(out), nil
}

// MissingRequired reports which required placeholders a template lacks.
func MissingRequired(tmpl string, required []string) []string {
	var out []string
	for _, r := range required {
		if !strings.Contains(tmpl, "{{"+r+"}}") {
			out = append(out, r)
		}
	}
	return out
}

// RenderToolSchemas renders the canonical tool block: tools sorted by name and
// schemas compacted, so the bytes only change when a schema changes.
func RenderToolSchemas(tools []wfcore.ToolDoc) string {
	if len(tools) == 0 {
		return ""
	}
	sorted := append([]wfcore.ToolDoc(nil), tools...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	var b strings.Builder
	for i, t := range sorted {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("### " + t.Name + "\n")
		var buf bytes.Buffer
		if err := json.Compact(&buf, t.Schema); err == nil {
			b.WriteString(buf.String())
		} else {
			b.Write(t.Schema)
		}
	}
	return b.String()
}
