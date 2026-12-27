// Package wftelemetry is the local-first telemetry sink (issue 0003). It records
// spans and counters only: prompts, tool arguments, file contents and outputs
// have no representation in these types, so a leak is a compile error rather
// than a review finding (grok-build guards content with config flags; pi relies
// on convention; DeepSeek's ledger ships content verbatim by default).
package wftelemetry

import (
	"sort"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Kind is the span kind.
type Kind string

const (
	KindTool Kind = "tool"
	KindLLM  Kind = "llm.request"
	KindTurn Kind = "turn"
)

// AttrKind is the value domain of one attribute. There is deliberately no
// free-text variant: an attribute is a flag, a count, an identifier, a hash or
// a member of a fixed vocabulary.
type AttrKind string

const (
	AttrBool   AttrKind = "bool"
	AttrInt    AttrKind = "int"
	AttrID     AttrKind = "id"
	AttrHash   AttrKind = "hash"
	AttrEnum   AttrKind = "enum"
	attrMaxLen          = 128
)

// Attr is one typed attribute value.
type Attr struct {
	K AttrKind
	B bool
	I int64
	S string // only for id/hash/enum, validated by the constructors
}

// BoolAttr, IntAttr, IDAttr, HashAttr and EnumAttr are the only ways to build an
// attribute, so an untrusted string cannot enter the store.
func BoolAttr(v bool) Attr { return Attr{K: AttrBool, B: v} }
func IntAttr(v int64) Attr { return Attr{K: AttrInt, I: v} }

// IDAttr accepts an identifier: no whitespace, printable, bounded length. A
// prompt, path with spaces or file body is rejected at construction.
func IDAttr(v string) Attr {
	if !validIdent(v) {
		return Attr{K: AttrEnum, S: "invalid"}
	}
	return Attr{K: AttrID, S: v}
}

// HashAttr accepts a lowercase hex digest.
func HashAttr(v string) Attr {
	if len(v) < 8 || len(v) > 128 || !isHex(v) {
		return Attr{K: AttrEnum, S: "invalid"}
	}
	return Attr{K: AttrHash, S: v}
}

// EnumAttr accepts a value from a fixed vocabulary.
func EnumAttr(v string) Attr {
	if !validIdent(v) {
		return Attr{K: AttrEnum, S: "invalid"}
	}
	return Attr{K: AttrEnum, S: v}
}

func validIdent(s string) bool {
	if s == "" || len(s) > attrMaxLen {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_', r == '-', r == '.', r == '/', r == ':', r == '@':
		default:
			return false
		}
	}
	return true
}

func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// Event is one recorded span or counter.
type Event struct {
	Session string
	Turn    string
	Kind    Kind
	Name    string // tool name or "model"
	Start   time.Time
	Dur     time.Duration
	Attrs   map[string]Attr
}

// Sink records events. Implementations must be safe for concurrent use.
type Sink interface {
	Emit(Event)
}

// Noop drops everything. It is what a disabled plugin provides, so callers do
// not branch on telemetry being present.
type Noop struct{}

func (Noop) Emit(Event) {}

// CacheHitRatio is cached/prompt, clamped to [0,1]. It returns -1 when nothing
// was billed, so a caller can render "n/a" instead of a fake 0%.
func CacheHitRatio(cached, prompt int64) float64 {
	if prompt <= 0 {
		return -1
	}
	r := float64(cached) / float64(prompt)
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}

// TurnAttrs builds the attribute set of a turn span from a typed outcome.
func TurnAttrs(reason wfcore.ExitKind) map[string]Attr {
	return map[string]Attr{
		"reason": EnumAttr(string(reason)),
	}
}

// ToolAttrs builds the attribute set of a tool span.
func ToolAttrs(tool string, ok bool) map[string]Attr {
	return map[string]Attr{
		"tool_id": IDAttr(tool),
		"ok":      BoolAttr(ok),
	}
}

// LLMAttrs builds the attribute set of one model response.
func LLMAttrs(u wfcore.Usage) map[string]Attr {
	return map[string]Attr{
		"prompt_tokens":      IntAttr(int64(u.InputTokens)),
		"completion_tokens":  IntAttr(int64(u.OutputTokens)),
		"cached_tokens":      IntAttr(int64(u.CacheReadTokens)),
		"cache_write_tokens": IntAttr(int64(u.CacheWriteTokens)),
		"total_tokens":       IntAttr(int64(u.TotalTokens)),
	}
}

// AttrKeys is the sorted key list of an attribute map (used by the schema check
// and the exporters so output is deterministic).
func AttrKeys(m map[string]Attr) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// allowedAttrs is the closed key set per kind. An unknown key is dropped and
// counted by the store rather than written.
var allowedAttrs = map[Kind]map[string]bool{
	KindTool: {"tool_id": true, "ok": true},
	KindLLM: {
		"prompt_tokens": true, "completion_tokens": true, "cached_tokens": true,
		"cache_write_tokens": true, "total_tokens": true,
	},
	KindTurn: {"reason": true},
}

// SchemaAttrs returns the sorted attribute keys declared for a kind. It is the
// single source of truth for the schema check (AC-9) and for golden/property tests.
func SchemaAttrs(kind Kind) []string {
	allowed, ok := allowedAttrs[kind]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(allowed))
	for k := range allowed {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Sanitize drops attributes outside the kind's schema. It returns the kept map
// and the number dropped.
func Sanitize(e Event) (map[string]Attr, int) {
	allowed, ok := allowedAttrs[e.Kind]
	if !ok {
		return nil, len(e.Attrs)
	}
	out := make(map[string]Attr, len(e.Attrs))
	dropped := 0
	for k, v := range e.Attrs {
		if !allowed[k] {
			dropped++
			continue
		}
		out[k] = v
	}
	return out, dropped
}

// canonicalToolID keeps a tool name usable as an identifier; the registry names
// are already safe, so this only guards against a future rename.
func canonicalToolID(name string) string {
	if validIdent(name) {
		return name
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			return r
		}
		return '_'
	}, name)
}
