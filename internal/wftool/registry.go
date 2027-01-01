// Package wftool implements the tool.registry execution pipeline (issue 0301).
package wftool

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Options wires the registry. All hooks are optional.
type Options struct {
	MaxParallel int
	ToolTimeout time.Duration
	Repair      func(name string, args json.RawMessage) (json.RawMessage, error)
	Shape       func(context.Context, *wfcore.ToolResult) *wfcore.ToolResult
	Redact      func(string) string
	PreExecute  func(context.Context, wfcore.ToolCall) error
	Telemetry   func(name string, d time.Duration, isError bool)
	// FoldThreshold is the number of externally-sourced tools above which the
	// catalog is folded behind search_tools (issue 1101 D1). Zero means
	// DefaultFoldThreshold; a negative value disables folding entirely.
	FoldThreshold int
	// AlwaysVisible names tools that are never folded even when they carry a
	// source. Built-ins are always visible already; this is for a small set of
	// externally-sourced tools the model should always see.
	AlwaysVisible []string
}

// Registry is a goroutine-safe ToolRegistry.
type Registry struct {
	mu      sync.RWMutex
	tools   map[string]wfcore.Tool
	schemas map[string]*jsonschema.Schema
	// sources maps tool name -> injecting plugin ("" = built in). Only sourced
	// tools are candidates for folding.
	sources map[string]string
	descs   map[string]string
	// activated holds folded tools the model retrieved via search_tools.
	activated      map[string]bool
	activationHook func([]string)
	searcher       wfcore.Tool
	// searchSchema is the compiled search_tools schema, resolved by lookup.
	searchSchema *jsonschema.Schema
	opts         Options
	guards       []func(context.Context, wfcore.ToolCall, wfcore.Tool) error
	preTool      func(context.Context, wfcore.ToolCall) (json.RawMessage, error)
	post         []func(context.Context, wfcore.ToolCall, *wfcore.ToolResult) *wfcore.ToolResult
}

// New returns an empty registry.
func New(opts Options) *Registry {
	if opts.MaxParallel <= 0 {
		opts.MaxParallel = 8
	}
	r := &Registry{
		tools: map[string]wfcore.Tool{}, schemas: map[string]*jsonschema.Schema{},
		sources: map[string]string{}, descs: map[string]string{}, activated: map[string]bool{},
		opts: opts,
	}
	r.searcher = searchTool{r: r}
	if s, err := compileSchema(searchToolName, r.searcher.Schema()); err == nil {
		r.searchSchema = s
	}
	return r
}

// SetRedactor installs the redaction choke point. The plugin wires it during
// Init, before any tool executes.
func (r *Registry) SetRedactor(f func(string) string) {
	r.mu.Lock()
	r.opts.Redact = f
	r.mu.Unlock()
}

func (r *Registry) redactText(s string) string {
	r.mu.RLock()
	f := r.opts.Redact
	r.mu.RUnlock()
	if f == nil {
		return s
	}
	return f(s)
}

// Register validates and stores a built-in tool. Invalid schema returns WF3001.
func (r *Registry) Register(name string, tool wfcore.Tool) error {
	return r.RegisterFrom("", name, tool)
}

// RegisterFrom validates and stores a tool injected by source. A non-empty
// source marks the tool as externally sourced, which makes it a candidate for
// folding behind search_tools (issue 1101 D1).
func (r *Registry) RegisterFrom(source, name string, tool wfcore.Tool) error {
	s, err := compileSchema(name, tool.Schema())
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF3001, Op: "tool_schema_invalid",
			Msg: fmt.Sprintf("tool %q schema is invalid: %v", name, err)}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[name] = tool
	r.schemas[name] = s
	r.sources[name] = source
	if d, ok := tool.(wfcore.ToolDescriber); ok {
		r.descs[name] = d.Description()
	}
	return nil
}

func compileSchema(name string, raw json.RawMessage) (*jsonschema.Schema, error) {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	url := "https://wf.local/tool/" + name + ".json"
	c := jsonschema.NewCompiler()
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

// Catalog describes every visible tool for prompt injection, sorted by name.
// When folding is active (issue 1101 D1) externally-sourced tools that the model
// has not retrieved yet are omitted and search_tools is appended instead.
func (r *Registry) Catalog() []wfcore.ToolDoc {
	r.mu.RLock()
	defer r.mu.RUnlock()
	fold := r.foldActiveLocked()
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		if !fold || r.visibleLocked(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	out := make([]wfcore.ToolDoc, 0, len(names)+1)
	for _, name := range names {
		out = append(out, r.docLocked(name))
	}
	if fold {
		out = append(out, wfcore.ToolDoc{
			Name:        searchToolName,
			Description: "Find tools that are not currently listed. Matching tools appear in the tool list on the next step.",
			Schema:      r.searcher.Schema(),
		})
	}
	return out
}

// foldActiveLocked reports whether the catalog is folded. Caller holds the lock.
func (r *Registry) foldActiveLocked() bool {
	if r.opts.FoldThreshold < 0 {
		return false
	}
	return r.deferredCountLocked() >= r.foldThreshold()
}

// visibleLocked reports whether a tool appears in a folded catalog.
func (r *Registry) visibleLocked(name string) bool {
	if r.sources[name] == "" || r.activated[name] {
		return true
	}
	for _, n := range r.opts.AlwaysVisible {
		if n == name {
			return true
		}
	}
	return false
}

func (r *Registry) KnownNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.tools)+1)
	for n := range r.tools {
		out = append(out, n)
	}
	if r.foldActiveLocked() {
		out = append(out, searchToolName)
	}
	sort.Strings(out)
	return out
}

// SetWriteGuard installs the plan/write guard, replacing any previous guard.
// Use AddWriteGuard when independent guards must all hold (for example the plan
// gate plus a policy trust gate).
func (r *Registry) SetWriteGuard(fn func(context.Context, wfcore.ToolCall, wfcore.Tool) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fn == nil {
		r.guards = nil
		return
	}
	r.guards = []func(context.Context, wfcore.ToolCall, wfcore.Tool) error{fn}
}

// AddWriteGuard appends a guard; every installed guard must pass, in order.
func (r *Registry) AddWriteGuard(fn func(context.Context, wfcore.ToolCall, wfcore.Tool) error) {
	if fn == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.guards = append(r.guards, fn)
}

func (r *Registry) guardList() []func(context.Context, wfcore.ToolCall, wfcore.Tool) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]func(context.Context, wfcore.ToolCall, wfcore.Tool) error(nil), r.guards...)
}

// SetPreTool installs the pre-tool hook (0601). It runs once per call, before
// argument repair and validation, so a rewritten input is still schema-checked.
func (r *Registry) SetPreTool(fn func(context.Context, wfcore.ToolCall) (json.RawMessage, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.preTool = fn
}

// AddPostTool appends a post-tool hook (0601). Hooks run in order after
// redaction and shaping; a nil result leaves the result unchanged.
func (r *Registry) AddPostTool(fn func(context.Context, wfcore.ToolCall, *wfcore.ToolResult) *wfcore.ToolResult) {
	if fn == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.post = append(r.post, fn)
}

func (r *Registry) hooks() (func(context.Context, wfcore.ToolCall) (json.RawMessage, error),
	[]func(context.Context, wfcore.ToolCall, *wfcore.ToolResult) *wfcore.ToolResult) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	post := append([]func(context.Context, wfcore.ToolCall, *wfcore.ToolResult) *wfcore.ToolResult(nil), r.post...)
	return r.preTool, post
}

// SetShaper installs the post-execution output shaper (called during plugin Init).
func (r *Registry) SetShaper(fn func(context.Context, *wfcore.ToolResult) *wfcore.ToolResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts.Shape = fn
}

// ExecuteBatch runs calls and returns results in call-index order.
func (r *Registry) ExecuteBatch(ctx context.Context, calls []wfcore.ToolCall) ([]wfcore.ToolResult, error) {
	return r.ExecuteBatchWithProgress(ctx, calls, 0, nil)
}

// ExecuteBatchWithProgress is ExecuteBatch with a mid-call progress sink. The
// generation is stamped on every frame so a consumer can drop a stale one.
func (r *Registry) ExecuteBatchWithProgress(ctx context.Context, calls []wfcore.ToolCall, gen message.Generation, sink wfcore.ProgressSink) ([]wfcore.ToolResult, error) {
	results := make([]wfcore.ToolResult, len(calls))
	for i := range results {
		results[i] = wfcore.ToolResult{ID: calls[i].ID, Name: calls[i].Name, IsError: true,
			Content: "WF3005: call was not executed"}
	}
	// Validate/resolve first; a bad call still gets a structured result.
	valid := make([]bool, len(calls))
	args := make([]json.RawMessage, len(calls))
	preTool, _ := r.hooks()
	for i, call := range calls {
		if ctx.Err() != nil {
			results[i] = r.errResult(call, wfcore.WF3005, "canceled before execution")
			continue
		}
		tool, schema, ok := r.lookup(call.Name)
		if !ok {
			results[i] = r.errResult(call, wfcore.WF3002, unknownMessage(call.Name, r.KnownNames()))
			continue
		}
		var guardErr error
		for _, guard := range r.guardList() {
			if guardErr = guard(ctx, call, tool); guardErr != nil {
				break
			}
		}
		if guardErr != nil {
			results[i] = r.errResult(call, wfcore.CodeOf(guardErr), guardErr.Error())
			continue
		}
		if r.opts.PreExecute != nil {
			if err := r.opts.PreExecute(ctx, call); err != nil {
				results[i] = r.errResult(call, wfcore.WF6001, "denied: "+err.Error())
				continue
			}
		}
		callArgs := call.Args
		if preTool != nil {
			rewritten, herr := preTool(ctx, call)
			if herr != nil {
				results[i] = r.errResult(call, wfcore.CodeOf(herr), herr.Error())
				continue
			}
			if len(rewritten) > 0 {
				callArgs = rewritten
			}
		}
		if r.opts.Repair != nil {
			repaired, err := r.opts.Repair(call.Name, callArgs)
			if err != nil {
				results[i] = r.errResult(call, wfcore.WF3001, "argument repair failed: "+err.Error())
				continue
			}
			callArgs = repaired
		}
		callArgs = aliasToolArgs(call.Name, callArgs)
		if err := validate(schema, callArgs); err != nil {
			results[i] = r.errResult(call, wfcore.WF3001, formatSchemaError(call.Name, tool.Schema(), callArgs, err))
			continue
		}
		valid[i] = true
		args[i] = callArgs
	}

	// Partition consecutive safe calls; unsafe calls run alone.
	for i := 0; i < len(calls); {
		if !valid[i] {
			i++
			continue
		}
		tool, _, _ := r.lookup(calls[i].Name)
		if tool.ParallelSafety(args[i]) == wfcore.ParallelUnsafe || tool.RequiresUserInteraction() {
			results[i] = r.invokeOne(ctx, calls[i], tool, args[i], gen, sink)
			i++
			continue
		}
		j := i
		for j < len(calls) && valid[j] {
			t, _, _ := r.lookup(calls[j].Name)
			if t.ParallelSafety(args[j]) != wfcore.ParallelSafe || t.RequiresUserInteraction() {
				break
			}
			j++
		}
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(r.opts.MaxParallel)
		for k := i; k < j; k++ {
			k := k
			g.Go(func() error {
				t, _, _ := r.lookup(calls[k].Name)
				results[k] = r.invokeOne(gctx, calls[k], t, args[k], gen, sink)
				return nil
			})
		}
		_ = g.Wait()
		i = j
	}
	return results, nil
}

func (r *Registry) lookup(name string) (wfcore.Tool, *jsonschema.Schema, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if name == searchToolName && r.foldActiveLocked() {
		return r.searcher, r.searchSchema, r.searchSchema != nil
	}
	t, ok := r.tools[name]
	return t, r.schemas[name], ok
}

func validate(s *jsonschema.Schema, args json.RawMessage) error {
	var v any
	if err := json.Unmarshal(args, &v); err != nil {
		return err
	}
	return s.Validate(v)
}

func (r *Registry) invokeOne(ctx context.Context, call wfcore.ToolCall, tool wfcore.Tool, args json.RawMessage, gen message.Generation, sink wfcore.ProgressSink) (res wfcore.ToolResult) {
	start := time.Now()
	// Post hooks see the effective arguments (after any PreTool rewrite).
	call.Args = args
	_, postHooks := r.hooks()
	defer func() {
		if p := recover(); p != nil {
			res = r.errResult(call, wfcore.WF3004, fmt.Sprintf("tool panic: %v", p))
		}
		if r.opts.Telemetry != nil {
			r.opts.Telemetry(call.Name, time.Since(start), res.IsError)
		}
	}()
	ictx := ctx
	if r.opts.ToolTimeout > 0 {
		var cancel context.CancelFunc
		ictx, cancel = context.WithTimeout(ctx, r.opts.ToolTimeout)
		defer cancel()
	}
	out, err := tool.Invoke(wfcore.WithToolProgress(ictx, call.ID, gen, sink), args)
	if err != nil {
		return r.errResult(call, wfcore.WF3004, err.Error())
	}
	content := out.Content
	if out.IsError {
		content = enrichToolError(call.Name, content)
	} else {
		content = enrichEmptyResult(call.Name, content)
	}
	res = wfcore.ToolResult{ID: call.ID, Name: call.Name, Content: content, IsError: out.IsError,
		StopTurn: out.StopTurn, FollowUps: out.FollowUps, Reminders: out.Reminders}
	// Reminders are advisory notes the tool attaches to its own output; they
	// ride with the content so the model sees them in the same result.
	if len(res.Reminders) > 0 {
		var b strings.Builder
		b.WriteString(res.Content)
		for _, r := range res.Reminders {
			b.WriteString("\n[reminder] " + r)
		}
		res.Content = b.String()
	}
	// Redaction runs first: the shaper may persist the text to disk, so a
	// secret must never reach the spill file.
	res.Content = r.redactText(res.Content)
	if r.opts.Shape != nil {
		shaped := r.opts.Shape(ctx, &res)
		if shaped != nil {
			res = *shaped
		}
	}
	// Post hooks run on the model-visible text and their additions are redacted
	// again, so a hook cannot reintroduce a secret.
	for _, fn := range postHooks {
		if out := fn(ctx, call, &res); out != nil {
			res = *out
			res.Content = r.redactText(res.Content)
		}
	}
	return res
}

func (r *Registry) errResult(call wfcore.ToolCall, code wfcore.WFCode, msg string) wfcore.ToolResult {
	msg = enrichToolError(call.Name, msg)
	// Callers passing err.Error() already include the WF code (as "WF6001 Op: …"
	// or "WF6001: …"); strip it so the canonical "WFxxxx: …" prefix appears once.
	prefix := string(code)
	if strings.HasPrefix(msg, prefix+": ") {
		msg = strings.TrimSpace(strings.TrimPrefix(msg, prefix+": "))
	} else if strings.HasPrefix(msg, prefix+" ") {
		msg = strings.TrimSpace(strings.TrimPrefix(msg, prefix+" "))
	}
	return wfcore.ToolResult{ID: call.ID, Name: call.Name, IsError: true,
		Content: r.redactText(string(code) + ": " + msg)}
}

func unknownMessage(name string, known []string) string {
	best := nearest(name, known)
	if best != "" {
		return fmt.Sprintf("unknown tool %q; did you mean %q?", name, best)
	}
	return fmt.Sprintf("unknown tool %q", name)
}

func nearest(target string, candidates []string) string {
	best, bestD := "", 1<<30
	for _, c := range candidates {
		d := levenshtein(target, c)
		if d < bestD {
			best, bestD = c, d
		}
	}
	if bestD <= len(target)/2+2 {
		return best
	}
	return ""
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := 0; j <= len(rb); j++ {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min3(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
		}
	}
	return d[len(ra)][len(rb)]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}
