package wfprompt

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// SegmentConfig overrides one factory's template.
type SegmentConfig struct {
	Template     string `toml:"template"`
	TemplateFile string `toml:"template_file"`
}

// Config is the context.prompt configuration. IncludeToolSchemas defaults to
// false because native tool declarations already ride on the provider request
// (Request.Tools); enabling it injects them a second time as text. Set it only
// for targets without native tool support.
type Config struct {
	InstructionFiles   []string                 `toml:"instruction_files"`
	MaxImportDepth     int                      `toml:"max_import_depth"`
	IncludeToolSchemas bool                     `toml:"include_tool_schemas"`
	IncludeMemory      bool                     `toml:"include_memory"`
	BoundaryOrder      uint16                   `toml:"boundary_order"`
	Segments           map[string]SegmentConfig `toml:"segments"`
}

// DefaultConfig returns the built-in behaviour.
func DefaultConfig() Config {
	return Config{
		InstructionFiles:   append([]string(nil), DefaultInstructionFiles...),
		MaxImportDepth:     4,
		IncludeToolSchemas: false,
		IncludeMemory:      true,
		BoundaryOrder:      1000,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if len(c.InstructionFiles) == 0 {
		c.InstructionFiles = d.InstructionFiles
	}
	if c.MaxImportDepth <= 0 {
		c.MaxImportDepth = d.MaxImportDepth
	}
	if c.BoundaryOrder == 0 {
		c.BoundaryOrder = d.BoundaryOrder
	}
	return c
}

// Assembler builds prompt assemblies from factories. It is goroutine-safe.
type Assembler struct {
	cfg Config

	mu        sync.RWMutex
	factories []Factory
}

// NewAssembler builds an assembler from the built-ins plus every registered
// factory. A registered factory with the same name replaces the built-in.
func NewAssembler(cfg Config) *Assembler {
	a := &Assembler{cfg: cfg.withDefaults()}
	for _, f := range builtins(a.cfg) {
		a.Add(f)
	}
	return a
}

// Add inserts or replaces a factory by name.
func (a *Assembler) Add(f Factory) {
	if f == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, existing := range a.factories {
		if existing.Name() == f.Name() {
			a.factories[i] = f
			return
		}
	}
	a.factories = append(a.factories, f)
}

// Config exposes the effective configuration.
func (a *Assembler) Config() Config { return a.cfg }

// Assemble renders the segments and freezes the prefix.
func (a *Assembler) Assemble(ctx context.Context, cx *Context) (*Assembly, error) {
	if cx == nil {
		cx = &Context{}
	}
	local := *cx
	if !a.cfg.IncludeToolSchemas {
		local.Tools = nil
	}
	if !a.cfg.IncludeMemory {
		local.Memory = ""
	}

	var all []Segment
	for _, f := range a.collectFactories() {
		segs, err := f.Build(ctx, &local)
		if err != nil {
			return nil, err
		}
		for i, seg := range segs {
			if seg.Name == "" {
				seg.Name = fmt.Sprintf("%s#%d", f.Name(), i)
			}
			if seg.Kind == "" {
				seg.Kind = KindDynamic
				if !f.Dynamic() {
					seg.Kind = KindPolicy
				}
			}
			if !validKind(seg.Kind) {
				return nil, kindErr(seg.Kind)
			}
			if seg.Order == 0 {
				seg.Order = f.Order()
			}
			if f.Dynamic() {
				seg.Dynamic = true
			}
			text, err := a.override(seg, f, &local)
			if err != nil {
				return nil, err
			}
			seg.Text = text
			if text == "" {
				continue
			}
			seg.Digest = digestOf(text)
			all = append(all, seg)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Order != all[j].Order {
			return all[i].Order < all[j].Order
		}
		return all[i].Name < all[j].Name
	})
	for i := 1; i < len(all); i++ {
		if all[i].Name == all[i-1].Name {
			return nil, &wfcore.WFError{Code: wfcore.WF4401, Op: "duplicate_segment",
				Msg: "duplicate prompt segment " + all[i].Name}
		}
	}

	var frozen []Segment
	var dynamic []Segment
	for _, seg := range all {
		if seg.Dynamic || seg.Order >= a.cfg.BoundaryOrder {
			seg.Dynamic = true
			dynamic = append(dynamic, seg)
			continue
		}
		frozen = append(frozen, seg)
	}
	prefix := joinSegments(frozen)
	asm := &Assembly{
		FrozenPrefix: []byte(prefix),
		Dynamic:      dynamic,
		Segments:     all,
		Digest:       digestOf(prefix),
	}
	return asm, nil
}

// collectFactories merges the assembler's own factories with the process-wide
// registry at assemble time, so a plugin registered after construction still
// contributes. Names registered here replace the assembler's own entry.
func (a *Assembler) collectFactories() []Factory {
	a.mu.RLock()
	own := append([]Factory(nil), a.factories...)
	a.mu.RUnlock()
	merged := map[string]Factory{}
	for _, f := range own {
		merged[f.Name()] = f
	}
	// The live registry wins over the construction-time snapshot so a plugin
	// registered later (or re-registered by a later graph) is the one used.
	for _, f := range Factories() {
		merged[f.Name()] = f
	}
	out := make([]Factory, 0, len(merged))
	for _, f := range merged {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// override applies a configured template to a segment when one is set.
func (a *Assembler) override(seg Segment, f Factory, cx *Context) (string, error) {
	sc, ok := a.cfg.Segments[seg.Name]
	if !ok {
		return seg.Text, nil
	}
	tmpl := sc.Template
	if sc.TemplateFile != "" {
		b, err := os.ReadFile(sc.TemplateFile)
		if err != nil {
			return "", &wfcore.WFError{Code: wfcore.WF4401, Op: "template_file",
				Msg: fmt.Sprintf("cannot read template %s: %v", sc.TemplateFile, err)}
		}
		tmpl = string(b)
	}
	if tmpl == "" {
		return seg.Text, nil
	}
	if missing := MissingRequired(tmpl, f.Required()); len(missing) > 0 {
		return "", &wfcore.WFError{Code: wfcore.WF4401, Op: "missing_placeholder",
			Msg:  fmt.Sprintf("template override for %q must keep %v", seg.Name, missing),
			Hint: "keep the placeholders so tool schemas and session context are injected"}
	}
	return Render(tmpl, cx)
}

// SchemaVersion is the digest of the tool-schema segment ("" when absent). The
// cache key changes when the enabled tool set changes.
func (a *Assembly) SchemaVersion() string {
	for _, s := range a.Segments {
		if s.Kind == KindToolSchema {
			return s.Digest
		}
	}
	return ""
}
