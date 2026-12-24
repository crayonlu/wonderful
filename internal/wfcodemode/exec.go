// Package wfcodemode implements the `codemode` tool: the model writes a short
// script that calls tools directly, and only the script's output and return
// value enter the conversation. Nested tool results never reach the model
// context, which is the whole point (pi's codemode does the same in a QuickJS
// VM; this uses a pure-Go JS engine so the static binary stays CGO-free).
package wfcodemode

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dop251/goja"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Options configures one execution.
type Options struct {
	// Registry is how a nested call reaches a real tool. It goes through the
	// registry, so guard, approval, redaction and shaping still apply.
	Registry wfcore.ToolRegistry
	// Catalog lists tools for ALL_TOOLS. Optional; the registry names are used
	// when it is nil.
	Catalog func() []wfcore.ToolDoc
	// Timeout bounds the script (default 60s).
	Timeout time.Duration
	// MaxOutputBytes bounds accumulated text() output (default 24 KiB).
	MaxOutputBytes int
	// Deny lists tool names a script may not call. The codemode tool itself is
	// always denied, so a script cannot recurse.
	Deny []string
}

// Result is what the model receives.
type Result struct {
	Output []string
	Value  any
	Calls  int
	Err    error
}

const (
	defaultTimeout   = 60 * time.Second
	defaultMaxOutput = 24 << 10
)

// exitSignal unwinds the VM when a script calls exit().
type exitSignal struct{}

// toolError is a tool failure surfaced to the script as a thrown Error.
type toolError struct{ msg string }

func (e toolError) Error() string { return e.msg }

// Run executes code and returns its output. A panic inside the VM is converted
// to an error; the caller never has to recover.
func Run(ctx context.Context, opts Options, code string) (res Result) {
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	if opts.MaxOutputBytes <= 0 {
		opts.MaxOutputBytes = defaultMaxOutput
	}
	deny := map[string]bool{"codemode": true}
	for _, d := range opts.Deny {
		deny[d] = true
	}

	vm := goja.New()
	st := &state{vm: vm, opts: opts, deny: deny, store: map[string]goja.Value{}}

	// exit() unwinds the VM with a sentinel panic; catch it here and keep the
	// output produced so far. Any other panic is a bug and is reported.
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(exitSignal); ok {
				res.Output = st.out
				res.Calls = st.calls
				return
			}
			panic(p)
		}
	}()

	timer := time.AfterFunc(opts.Timeout, func() { vm.Interrupt("codemode timeout") })
	defer timer.Stop()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			vm.Interrupt("codemode canceled")
		case <-stop:
		}
	}()

	if err := st.install(); err != nil {
		res.Err = err
		return res
	}
	src := "(function(){\n" + code + "\n})()"
	val, err := vm.RunString(src)
	if err != nil {
		if _, ok := err.(*goja.InterruptedError); ok {
			res.Output = st.out
			res.Err = fmt.Errorf("WF3101: script stopped: %v", err)
			return res
		}
		res.Output = st.out
		res.Err = fmt.Errorf("WF3101: script error: %v", err)
		return res
	}
	if val != nil && !goja.IsUndefined(val) && !goja.IsNull(val) {
		res.Value = val.Export()
	}
	res.Output = st.out
	res.Calls = st.calls
	return res
}

type state struct {
	vm     *goja.Runtime
	opts   Options
	deny   map[string]bool
	out    []string
	calls  int
	store  map[string]goja.Value
	exited bool
}

// install defines the script environment: tools, ALL_TOOLS, text, exit, store,
// load. Nothing else is exposed (no fetch, timers, process or modules).
func (s *state) install() error {
	tools := s.vm.NewObject()
	names := s.names()
	for _, n := range names {
		name := n
		if s.deny[name] {
			continue
		}
		fn := func(call goja.FunctionCall) goja.Value {
			return s.callTool(name, call)
		}
		if err := tools.Set(name, fn); err != nil {
			return err
		}
		if alias := identifier(name); alias != name {
			_ = tools.Set(alias, fn)
		}
	}
	if err := s.vm.Set("tools", tools); err != nil {
		return err
	}

	catalog := s.docs()
	all := make([]any, 0, len(catalog))
	for _, d := range catalog {
		if s.deny[d.Name] {
			continue
		}
		all = append(all, map[string]any{"name": d.Name, "description": firstLine(string(d.Schema))})
	}
	if err := s.vm.Set("ALL_TOOLS", all); err != nil {
		return err
	}
	if err := s.vm.Set("text", func(call goja.FunctionCall) goja.Value {
		s.appendText(call.Argument(0))
		return goja.Undefined()
	}); err != nil {
		return err
	}
	if err := s.vm.Set("exit", func(goja.FunctionCall) goja.Value {
		s.exited = true
		panic(exitSignal{})
	}); err != nil {
		return err
	}
	if err := s.vm.Set("store", func(call goja.FunctionCall) goja.Value {
		s.store[call.Argument(0).String()] = call.Argument(1)
		return goja.Undefined()
	}); err != nil {
		return err
	}
	return s.vm.Set("load", func(call goja.FunctionCall) goja.Value {
		if v, ok := s.store[call.Argument(0).String()]; ok {
			return v
		}
		return goja.Undefined()
	})
}

func (s *state) appendText(v goja.Value) {
	var text string
	switch {
	case v == nil || goja.IsUndefined(v) || goja.IsNull(v):
		return
	default:
		if str, ok := v.Export().(string); ok {
			text = str
		} else if b, err := json.Marshal(v.Export()); err == nil {
			text = string(b)
		} else {
			text = v.String()
		}
	}
	if len(text) > s.opts.MaxOutputBytes {
		text = text[:s.opts.MaxOutputBytes] + "...[truncated]"
	}
	s.out = append(s.out, text)
}

// callTool runs one nested tool call through the registry and converts its
// content back into a JS value (JSON when it parses, otherwise a string).
func (s *state) callTool(name string, call goja.FunctionCall) goja.Value {
	if s.opts.Registry == nil {
		panic(s.vm.NewTypeError("no tool registry"))
	}
	args := "{}"
	if len(call.Arguments) > 0 {
		if b, err := json.Marshal(call.Arguments[0].Export()); err == nil {
			args = string(b)
		}
	}
	s.calls++
	res, err := s.opts.Registry.ExecuteBatch(context.Background(), []wfcore.ToolCall{{
		ID: message.ToolCallID(fmt.Sprintf("cm-%d", s.calls)), Name: name, Args: json.RawMessage(args),
	}})
	if err != nil {
		panic(s.vm.NewGoError(toolError{msg: err.Error()}))
	}
	if len(res) == 0 {
		panic(s.vm.NewGoError(toolError{msg: "tool returned no result"}))
	}
	r := res[0]
	if r.IsError {
		panic(s.vm.NewGoError(toolError{msg: r.Content}))
	}
	var v any
	if err := json.Unmarshal([]byte(r.Content), &v); err == nil {
		return s.vm.ToValue(v)
	}
	return s.vm.ToValue(r.Content)
}

// names is the sorted tool-name list the script may see.
func (s *state) names() []string {
	if s.opts.Catalog != nil {
		docs := s.opts.Catalog()
		out := make([]string, 0, len(docs))
		for _, d := range docs {
			out = append(out, d.Name)
		}
		sort.Strings(out)
		return out
	}
	if s.opts.Registry == nil {
		return nil
	}
	out := append([]string(nil), s.opts.Registry.KnownNames()...)
	sort.Strings(out)
	return out
}

func (s *state) docs() []wfcore.ToolDoc {
	if s.opts.Catalog != nil {
		return s.opts.Catalog()
	}
	out := make([]wfcore.ToolDoc, 0, len(s.names()))
	for _, n := range s.names() {
		out = append(out, wfcore.ToolDoc{Name: n})
	}
	return out
}

// identifier maps a tool name to a valid JS identifier so `tools.my_tool` works
// as well as `tools["my-tool"]`.
func identifier(name string) string {
	var b strings.Builder
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_', r == '$':
			b.WriteRune(r)
		case r >= '0' && r <= '9' && i > 0:
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
