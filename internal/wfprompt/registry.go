package wfprompt

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Factory contributes zero or more prompt segments. Implementations must be
// safe for concurrent Build calls.
type Factory interface {
	// Name is the stable id, also the key for template overrides.
	Name() string
	// Order is the default position; smaller comes first.
	Order() uint16
	// Dynamic reports whether the segments belong after the boundary.
	Dynamic() bool
	// Required lists template placeholders an override must keep.
	Required() []string
	// Build returns the segments for this context. Returning nil omits the
	// factory for this assembly (for example: no tools configured).
	Build(ctx context.Context, cx *Context) ([]Segment, error)
}

// staticFactory is the common case: one fixed-order segment from a template.
type staticFactory struct {
	name     string
	kind     Kind
	order    uint16
	template string
	required []string
	build    func(context.Context, *Context) (string, error)
	when     func(*Context) bool
	dynamic  bool
}

func (f staticFactory) Name() string       { return f.name }
func (f staticFactory) Order() uint16      { return f.order }
func (f staticFactory) Dynamic() bool      { return false }
func (f staticFactory) Required() []string { return f.required }

func (f staticFactory) Build(ctx context.Context, cx *Context) ([]Segment, error) {
	if f.when != nil && !f.when(cx) {
		return nil, nil
	}
	text := f.template
	if f.build != nil {
		built, err := f.build(ctx, cx)
		if err != nil {
			return nil, err
		}
		if built == "" {
			return nil, nil
		}
		text = built
	}
	text, err := Render(text, cx)
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, nil
	}
	return []Segment{{Name: f.name, Kind: f.kind, Order: f.order, Text: text}}, nil
}

// NewStatic builds a one-off factory for a caller that needs to add a section
// at runtime (a plan-mode instruction, a subagent preamble, ...).
func NewStatic(name string, kind Kind, order uint16, tmpl string, required ...string) Factory {
	return staticFactory{name: name, kind: kind, order: order, template: tmpl, required: required}
}

// NewDynamic builds a one-off factory whose segment belongs after the boundary.
func NewDynamic(name string, order uint16, tmpl string) Factory {
	return staticFactory{name: name, kind: KindDynamic, order: order, template: tmpl, dynamic: true}
}

var (
	regMu    sync.RWMutex
	registry = map[string]Factory{}
)

// RegisterFactory adds a factory to the process-wide set used by every
// assembler. Re-registering the same name replaces it, which is how a plugin
// can refine a built-in section.
func RegisterFactory(f Factory) {
	if f == nil || f.Name() == "" {
		panic("wfprompt: factory needs a name")
	}
	regMu.Lock()
	defer regMu.Unlock()
	registry[f.Name()] = f
}

// Factories returns the registered factories sorted by (order, name).
func Factories() []Factory {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Factory, 0, len(registry))
	for _, f := range registry {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order() != out[j].Order() {
			return out[i].Order() < out[j].Order()
		}
		return out[i].Name() < out[j].Name()
	})
	return out
}

func validKind(k Kind) bool {
	switch k {
	case KindIdentity, KindPolicy, KindInstruction, KindImport, KindToolSchema, KindDynamic:
		return true
	}
	return false
}

func kindErr(k Kind) error {
	return &wfcore.WFError{Code: wfcore.WF4401, Op: "invalid_segment_kind",
		Msg: fmt.Sprintf("unknown segment kind %q", k)}
}
