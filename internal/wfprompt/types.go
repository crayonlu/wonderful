// Package wfprompt assembles the system prompt (issue 0205).
//
// The design is a factory: anything with something to say in the prompt — a
// built-in section, a plugin, or a one-off caller — contributes a Factory. The
// assembler sorts the resulting segments by (order, name), freezes everything
// that must stay byte-stable into FrozenPrefix, and keeps per-turn material in
// Dynamic so it can never disturb the cached prefix.
package wfprompt

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Kind is the role a segment plays in the prompt.
type Kind string

const (
	KindIdentity    Kind = "identity"
	KindPolicy      Kind = "policy"
	KindInstruction Kind = "instruction_file"
	KindImport      Kind = "import"
	KindToolSchema  Kind = "tool_schema"
	KindDynamic     Kind = "dynamic"
)

// Segment is one ordered block of prompt text.
type Segment struct {
	Name    string `json:"name"`
	Kind    Kind   `json:"kind"`
	Order   uint16 `json:"order"`
	Dynamic bool   `json:"dynamic,omitempty"`
	Text    string `json:"text"`
	Digest  string `json:"digest"`
}

// Assembly is the result of one assembly. FrozenPrefix is what the provider
// sees as the system prompt; Dynamic must be injected as separate context so
// the prefix stays byte-identical.
type Assembly struct {
	FrozenPrefix []byte    `json:"-"`
	Dynamic      []Segment `json:"dynamic,omitempty"`
	Segments     []Segment `json:"segments"`
	Digest       string    `json:"digest"`
}

// DynamicText renders the per-turn context block.
func (a *Assembly) DynamicText() string { return joinSegments(a.Dynamic) }

// Prefix returns the frozen prefix as a string.
func (a *Assembly) Prefix() string { return string(a.FrozenPrefix) }

// CacheKey identifies the provider prompt cache entry. Only the prefix digest
// and the schema version participate: dynamic context must not invalidate it.
func (a *Assembly) CacheKey(provider, model, schemaVersion string) string {
	h := sha256.New()
	for _, s := range []string{provider, model, schemaVersion, a.Digest} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Context is everything a factory may look at. It is rebuilt per assembly and
// never retained.
type Context struct {
	Workspace string
	GitRoot   string
	Model     string
	Effort    string
	SessionID string
	Now       time.Time
	// Tools are the model-facing schemas of the enabled tools.
	Tools []wfcore.ToolDoc
	// Memory is the truncated MEMORY.md entrypoint (0203).
	Memory string
	// Vars carries plugin-specific values into templates.
	Vars map[string]string
}

func (c *Context) workspace() string {
	if c == nil {
		return ""
	}
	return c.Workspace
}

func (c *Context) now() time.Time {
	if c == nil || c.Now.IsZero() {
		// Local date is the contract: 0205's date-rollover reminder in
		// wfrun compares against time.Now().Format("2006-01-02"). Using
		// UTC here would emit a false rollover reminder whenever local and
		// UTC calendar dates differ.
		return time.Now()
	}
	return c.Now
}

func (c *Context) varValue(key string) (string, bool) {
	if c == nil {
		return "", false
	}
	switch key {
	case "WF_WORKSPACE":
		return c.Workspace, true
	case "WF_MODEL":
		return c.Model, true
	case "WF_EFFORT":
		return c.Effort, true
	case "WF_DATE":
		return c.now().Format("2006-01-02"), true
	case "WF_SESSION_ID":
		return c.SessionID, true
	case "WF_MEMORY":
		return c.Memory, true
	case "WF_TOOL_SCHEMAS":
		return RenderToolSchemas(c.Tools), true
	case "WF_SESSION_HINT":
		return SessionHint(c), true
	}
	if c.Vars != nil {
		if v, ok := c.Vars[key]; ok {
			return v, true
		}
	}
	return "", false
}

// SessionHint is the one-line context baked into the identity segment. It only
// changes when the workspace or model changes, which is a new session anyway.
func SessionHint(c *Context) string {
	ws := c.workspace()
	if ws == "" {
		ws = "(unset)"
	}
	model := ""
	if c != nil {
		model = c.Model
	}
	if model == "" {
		model = "(unset)"
	}
	return "Workspace: " + ws + ". Model: " + model + "."
}

// digestOf hashes one segment's text.
func digestOf(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// joinSegments renders the frozen prefix. Segments are separated by a blank
// line and never end with trailing whitespace, so the bytes are deterministic.
func joinSegments(segs []Segment) string {
	var b strings.Builder
	for i, s := range segs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(strings.TrimRight(s.Text, "\n"))
	}
	return b.String()
}
