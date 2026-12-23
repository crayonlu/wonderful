package wfmcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// The name budget follows grok-build: a provider-facing tool name is at most 64
// characters and the directory key at most 256.
const (
	toolNameMax = 64
	hashSuffix  = 8
)

// Sanitize maps a name onto [A-Za-z0-9_]. Dots, dashes and whitespace all
// become underscores, so `a.b` and `a-b` are indistinguishable after this step.
func Sanitize(name string) string {
	if name == "" {
		return "x"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Canonical collapses the characters Sanitize erases, so two server names that
// differ only by "-" or "_" cannot be told apart in the namespace and are
// rejected instead of silently merged.
func Canonical(name string) string {
	return strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(name))
}

// ToolName builds the model-facing name: mcp__<server>__<tool>. Names longer
// than the budget keep a readable prefix plus a sha256 suffix.
func ToolName(server, tool string) string {
	base := "mcp__" + Sanitize(server) + "__" + Sanitize(tool)
	if len(base) <= toolNameMax {
		return base
	}
	sum := sha256.Sum256([]byte(server + "\x00" + tool))
	suffix := hex.EncodeToString(sum[:])[:hashSuffix]
	keep := toolNameMax - len(suffix) - 1
	prefix := base[:keep]
	if i := strings.LastIndex(prefix, "_"); i > len("mcp__") {
		prefix = prefix[:i]
	}
	return prefix + "_" + suffix
}

// EncodeID is a reversible pin identifier: every non-alphanumeric byte becomes
// "-hh", and the empty name becomes "-00".
func EncodeID(name string) string {
	if name == "" {
		return "mcp_-00"
	}
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "-%02x", c)
	}
	return "mcp_" + b.String()
}

// DecodeID reverses EncodeID.
func DecodeID(id string) (string, error) {
	const prefix = "mcp_"
	if !strings.HasPrefix(id, prefix) {
		return "", &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_identifier", Msg: id + " is not an mcp identifier"}
	}
	body := id[len(prefix):]
	if body == "-00" {
		return "", nil
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '-' {
			b.WriteByte(c)
			continue
		}
		if i+3 > len(body) {
			return "", &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_identifier", Msg: "truncated escape in " + id}
		}
		var v int
		if _, err := fmt.Sscanf(body[i+1:i+3], "%02x", &v); err != nil {
			return "", &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_identifier", Msg: "bad escape in " + id}
		}
		b.WriteByte(byte(v))
		i += 2
	}
	return b.String(), nil
}

// ValidateServerNames rejects two servers that would share a namespace.
func ValidateServerNames(names []string) error {
	seen := map[string]string{}
	for _, n := range names {
		key := Canonical(n)
		if other, ok := seen[key]; ok {
			return &wfcore.WFError{Code: wfcore.WF6602, Op: "mcp_namespace",
				Msg:  "servers " + other + " and " + n + " differ only by - or _",
				Hint: "rename one; their tool namespaces would merge"}
		}
		seen[key] = n
	}
	return nil
}
