package wfcontext

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Spiller is the L0 sink: it replaces an oversized tool result with a bounded
// view and keeps the full text retrievable (issue 0308's spill service).
type Spiller interface {
	Spill(ctx context.Context, tool, content string) (view string, ok bool)
}

// Compactor is the context.compact implementation (issue 0202).
type Compactor struct {
	cfg   Config
	meter Meter
	sum   Summarizer
	spill Spiller
	// project returns the provider-visible occupancy (system + tools + messages)
	// when a token meter is available. The per-message meter below only counts
	// messages, which undercounts by the fixed prompt overhead and can keep the
	// trigger permanently out of reach on a small window.
	project func([]message.Message) (int, bool)
	// redact is the secret choke point installed by the plugin; nil is identity.
	redact func(string) string
	// redactResolve resolves the choke point at call time. redact.default may
	// initialise after context.compact in the shipped graph, so resolving it
	// eagerly here would install identity and silently leave the handoff file
	// unredacted. SetRedactor is still available for direct wiring in tests.
	redactResolve func() func(string) string
	// live returns host-owned runtime state (running jobs, pending todos,
	// running subagents) to re-inject after compaction.
	live func() wfcore.RuntimeState

	mu       sync.Mutex
	failures int
	cache    map[[32]byte]SummaryOut

	calls atomic.Int64
}

// New builds a compactor.
func New(cfg Config, meter Meter, sum Summarizer) *Compactor {
	if meter == nil {
		meter = Estimator{}
	}
	return &Compactor{cfg: cfg.withDefaults(), meter: meter, sum: sum, cache: map[[32]byte]SummaryOut{}}
}

// WindowTokens returns the configured model context window in tokens (0835).
func (c *Compactor) WindowTokens() int {
	return c.cfg.WindowTokens
}

// SetSpiller installs the L0 spill sink.
func (c *Compactor) SetSpiller(s Spiller) { c.spill = s }

// SetRedactor installs the secret choke point used by writeHandoff. The durable
// log already applies it; this covers the handoff file on disk.
func (c *Compactor) SetRedactor(f func(string) string) { c.redact = f }

// SetRedactorResolver installs a lookup that runs at write time instead of
// Init time, so a dependency that initialises later (redact.default) is still
// found.
func (c *Compactor) SetRedactorResolver(f func() func(string) string) { c.redactResolve = f }

// redactor is the choke point actually applied, resolving lazily when needed.
func (c *Compactor) redactor() func(string) string {
	if c.redact != nil {
		return c.redact
	}
	if c.redactResolve != nil {
		if f := c.redactResolve(); f != nil {
			return f
		}
	}
	return func(s string) string { return s }
}

// SetProjection installs the total-occupancy estimate used for the trigger.
func (c *Compactor) SetProjection(fn func([]message.Message) (int, bool)) { c.project = fn }

// SetSummarizer overrides the L2 summariser. The plugin installs a provider
// backed one; a host that already summarised elsewhere, and tests, install
// their own.
func (c *Compactor) SetSummarizer(s Summarizer) { c.sum = s }

// RedactorInstalled reports whether a real choke point (not the identity
// fallback) is in place. It is the assertion a test uses to prove a plugin
// graph actually installed redaction rather than silently falling back.
func (c *Compactor) RedactorInstalled() bool {
	if c.redact != nil {
		return true
	}
	if c.redactResolve == nil {
		return false
	}
	return c.redactResolve() != nil
}

// SetRuntimeState installs the live-state provider (wfcore.RuntimeStateCompactor).
func (c *Compactor) SetRuntimeState(fn func() wfcore.RuntimeState) { c.live = fn }

// runtimeState renders the post-compaction block, including live host state
// when a provider is installed.
func (c *Compactor) runtimeState(p *Plan, before, after, level int) string {
	var st wfcore.RuntimeState
	if c.live != nil {
		st = c.live()
	}
	return BuildRuntimeState(p, before, after, level, st)
}

// projected is the occupancy the provider will see: the meter's projection when
// available, otherwise the per-message estimate.
func (c *Compactor) projected(msgs []message.Message) int {
	if c.project != nil {
		if n, ok := c.project(msgs); ok {
			return n
		}
	}
	return c.meter.Estimate(msgs)
}

// Config exposes the effective configuration.
func (c *Compactor) Config() Config { return c.cfg }

// SummaryCalls is the number of model summary requests made (AC-5 evidence).
func (c *Compactor) SummaryCalls() int64 { return c.calls.Load() }

// Compact implements wfcore.Compactor. It returns nil when the context fits or
// when the failure breaker has tripped.
func (c *Compactor) Compact(ctx context.Context, msgs []message.Message) (*wfcore.CompactOutcome, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(msgs) < 4 {
		return nil, nil
	}
	before := c.projected(msgs)
	if before < c.cfg.triggerTokens() {
		return nil, nil
	}
	if c.tripped() {
		return nil, nil
	}
	// L0: spill oversized tool results before anything else, so the plan and
	// the summary input both see the bounded view. If that alone fits the
	// budget, no summary is needed.
	msgs = c.SpillResults(ctx, msgs)
	before = c.projected(msgs)
	if before < c.cfg.triggerTokens() {
		return nil, nil
	}
	plan, err := BuildPlan(msgs, c.meter, c.cfg)
	if err != nil {
		return nil, err
	}
	out, level, err := c.summarize(ctx, plan)
	if err != nil {
		// A truncated summary is a configuration signal, not a transient fault:
		// surface it instead of hiding it behind a prune-only fallback.
		if wfcore.CodeOf(err) == wfcore.WF4202 {
			return nil, err
		}
		// Level 6: L1 only, no compaction event is written.
		view := ApplyPruneOnly(plan, msgs)
		if len(plan.Prune) == 0 {
			return nil, &wfcore.WFError{Code: wfcore.WF4203, Op: "ladder_exhausted",
				Msg: "compaction failed and nothing could be pruned", Hint: err.Error()}
		}
		return &wfcore.CompactOutcome{Messages: view}, nil
	}
	runtimeState := c.runtimeState(plan, before, 0, level)
	view := ApplyPlan(plan, out.Text, runtimeState)
	after := c.meter.Estimate(view)
	if after >= before {
		return nil, &wfcore.WFError{Code: wfcore.WF4203, Op: "no_reduction",
			Msg: fmt.Sprintf("compaction did not reduce tokens (%d -> %d)", before, after)}
	}
	if after > c.cfg.WindowTokens {
		return nil, &wfcore.WFError{Code: wfcore.WF4203, Op: "still_over_window",
			Msg: fmt.Sprintf("compacted view still exceeds the window (%d > %d)", after, c.cfg.WindowTokens)}
	}
	ev := &wfcore.CompactionEvent{
		Summary:      out.Text,
		RuntimeState: c.runtimeState(plan, before, after, level),
		FirstKept:    plan.FirstKept,
		TokensBefore: before,
		TokensAfter:  after,
		Trigger:      "auto",
		Mode:         "summary",
		Level:        level,
		Details: map[string]any{
			"pruned_results":  len(plan.Prune),
			"prefix_messages": len(plan.Prefix),
			"tail_messages":   len(plan.Tail),
		},
		Usage: out.Usage,
	}
	c.succeeded()
	if c.cfg.HandoffDir != "" {
		writeHandoff(c.cfg.HandoffDir, ev, c.redactor())
	}
	return &wfcore.CompactOutcome{Event: ev}, nil
}

// SpillResults applies L0 to every tool result above spill_bytes. It is pure
// with respect to msgs and is safe to call on its own.
func (c *Compactor) SpillResults(ctx context.Context, msgs []message.Message) []message.Message {
	if c.spill == nil {
		return msgs
	}
	out := append([]message.Message(nil), msgs...)
	for i, m := range out {
		r, ok := m.(message.ItemToolResult)
		if !ok || r.IsError {
			continue
		}
		text := itemText(r)
		if len(text) <= c.cfg.SpillBytes {
			continue
		}
		view, ok := c.spill.Spill(ctx, "tool", text)
		if !ok {
			continue
		}
		r.Content = []message.Content{{Type: "text", Text: view}}
		out[i] = r
	}
	return out
}

// Precompute summarises the prefix that the next trigger would cut, caching it
// by digest. It is safe to call from a background goroutine.
func (c *Compactor) Precompute(ctx context.Context, msgs []message.Message) error {
	if !c.cfg.Precompute || len(msgs) < 4 {
		return nil
	}
	before := c.projected(msgs)
	if before < c.cfg.triggerTokens()-c.cfg.PrecomputeLeadToken {
		return nil
	}
	plan, err := BuildPlan(msgs, c.meter, c.cfg)
	if err != nil {
		return nil
	}
	if _, ok := c.cached(plan.Digest); ok {
		return nil
	}
	out, err := c.call(ctx, plan.Prefix)
	if err != nil {
		return nil
	}
	c.mu.Lock()
	c.cache[plan.Digest] = out
	c.mu.Unlock()
	return nil
}

// summarize runs the 6-level ladder. It returns the summary and the level that
// produced it; an error means the ladder is exhausted (level 6).
func (c *Compactor) summarize(ctx context.Context, plan *Plan) (SummaryOut, int, error) {
	if out, ok := c.cached(plan.Digest); ok {
		return out, 0, nil // precomputed, no model call
	}
	// Level 1: verbatim input, bounded retry on transient errors.
	for attempt := 0; attempt < 2; attempt++ {
		out, err := c.call(ctx, plan.Prefix)
		if err == nil {
			return out, 1, nil
		}
		if wfcore.CodeOf(err) == wfcore.WF4202 || ctx.Err() != nil {
			// A truncated summary means the input is too large: go to the
			// no-LLM path instead of asking again.
			c.failed()
			return SummaryOut{}, 0, err
		}
		if !transient(err) {
			break
		}
	}
	// Level 2: tool bodies trimmed to head/tail lines.
	trimmed := trimToolResults(plan.Prefix, 100)
	if out, err := c.call(ctx, trimmed); err == nil {
		return out, 2, nil
	}
	// Level 3: drop the oldest quarter, then half, then three quarters.
	for _, f := range []float64{0.25, 0.5, 0.75} {
		if out, err := c.call(ctx, dropOldest(trimmed, f)); err == nil {
			return out, 3, nil
		}
		if ctx.Err() != nil {
			return SummaryOut{}, 0, ctx.Err()
		}
	}
	// Level 4: scale tool bodies down.
	for _, r := range []float64{0.85, 0.7, 0.5, 0.35} {
		if out, err := c.call(ctx, scaleToolResults(trimmed, r)); err == nil {
			return out, 4, nil
		}
		if ctx.Err() != nil {
			return SummaryOut{}, 0, ctx.Err()
		}
	}
	// Level 5: no-LLM extractive summary.
	if !c.cfg.DisableExtractive {
		c.failed()
		text := ExtractiveSummary(plan.Prefix)
		if strings.TrimSpace(text) != "" {
			return SummaryOut{Text: text, Stop: message.StopEndTurn}, 5, nil
		}
	}
	// Level 6: caller falls back to prune-only.
	c.failed()
	return SummaryOut{}, 0, &wfcore.WFError{Code: wfcore.WF4203, Op: "ladder_exhausted",
		Msg: "all summary levels failed"}
}

func (c *Compactor) call(ctx context.Context, msgs []message.Message) (SummaryOut, error) {
	if c.sum == nil {
		return SummaryOut{}, &wfcore.WFError{Code: wfcore.WF4203, Op: "no_summarizer", Msg: "no summariser configured"}
	}
	if err := ctx.Err(); err != nil {
		return SummaryOut{}, err
	}
	c.calls.Add(1)
	return c.sum.Summarize(ctx, msgs, "")
}

func (c *Compactor) cached(d [32]byte) (SummaryOut, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.cache[d]
	return v, ok
}

func (c *Compactor) tripped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failures >= c.cfg.MaxConsecutiveFailures
}

func (c *Compactor) failed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures++
}

func (c *Compactor) succeeded() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = 0
}

// ResetBreaker clears the failure counter (manual compaction or a new session).
func (c *Compactor) ResetBreaker() {
	c.succeeded()
}

// transient reports whether a summary failure may be retried.
func transient(err error) bool {
	switch wfcore.CodeOf(err) {
	case wfcore.WF2001:
		return false
	}
	lower := strings.ToLower(err.Error())
	for _, s := range []string{"timeout", "deadline", "connection", "unexpected eof", "stream", "503", "502", "429"} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// BuildRuntimeState renders the host-owned <runtime-state> block. It never
// touches the system prompt, so the prefix stays byte-identical. Live state is
// included because compaction is exactly when the model loses track of work
// that is still in flight (grok-build does the same in its post-compaction
// <system-reminder>: running background tasks, TODO list, running subagents).
func BuildRuntimeState(p *Plan, before, after, level int, live wfcore.RuntimeState) string {
	var b strings.Builder
	b.WriteString("<runtime-state>\n")
	if after > 0 {
		fmt.Fprintf(&b, "compaction: level=%d tokens_before=%d tokens_after=%d\n", level, before, after)
	} else {
		fmt.Fprintf(&b, "compaction: level=%d tokens_before=%d\n", level, before)
	}
	if files := touchedFiles(p.Prefix); len(files) > 0 {
		b.WriteString("files_changed: " + strings.Join(files, ", ") + "\n")
	}
	if len(live.Jobs) > 0 {
		b.WriteString("background_jobs_running:\n")
		for _, j := range live.Jobs {
			b.WriteString("- " + j + "\n")
		}
	}
	if len(live.Subagents) > 0 {
		b.WriteString("subagents_running:\n")
		for _, s := range live.Subagents {
			b.WriteString("- " + s + "\n")
		}
	}
	if len(live.Todos) > 0 {
		b.WriteString("todos_open:\n")
		for _, t := range live.Todos {
			b.WriteString("- " + t + "\n")
		}
	}
	if errs := recentErrors(p.Prefix, 3); len(errs) > 0 {
		b.WriteString("recent_failures:\n")
		for _, e := range errs {
			b.WriteString("- " + e + "\n")
		}
	}
	b.WriteString("</runtime-state>")
	return b.String()
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// writeHandoff persists the human-editable L3 handoff document.
// writeHandoff persists the human-editable L3 handoff document. It is a second
// egress of model-produced text, so the same redaction choke point applies: the
// redactor is installed by the plugin from redact.default.
func writeHandoff(dir string, ev *wfcore.CompactionEvent, redact func(string) string) {
	if redact == nil {
		redact = func(s string) string { return s }
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	body := "# Handoff\n\n" + redact(ev.RuntimeState) + "\n\n" + redact(ev.Summary) + "\n"
	name := fmt.Sprintf("handoff-%d.md", time.Now().UTC().UnixNano())
	_ = os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)
}
