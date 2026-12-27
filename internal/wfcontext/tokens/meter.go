package tokens

import (
	"context"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Meter is the single source of truth for context occupancy and usage
// accounting (issue 0201). It is goroutine-safe.
type Meter struct {
	cfg    Config
	ledger *Ledger
	clock  func() time.Time

	mu      sync.Mutex
	models  map[string]*ratioModel
	anchor  *anchor
	stale   bool
	session Usage
	// spendMicros is the known cost total; missing counts calls without cost.
	spendMicros uint64
	costMissing uint64
	calls       uint64

	cache    cacheState
	hasCache bool

	warned map[int]bool

	// lastUnits/lastValid describe the projection the engine used for the
	// request that is now being observed, so calibration compares like values.
	lastUnits float64
	lastValid bool
}

// anchor is the last provider sample plus the message-surface price it was
// measured with. Later projections apply a signed surface delta instead of
// re-estimating the whole context, so a compaction shrinks the projection
// while the provider anchor stays valid (deepseek's surface model).
type anchor struct {
	tokens  uint64 // provider total (or prompt+completion when absent)
	surface uint64 // message price sum at sample time
}

// New builds a meter. ledger may be nil (persistence disabled).
func New(cfg Config, ledger *Ledger) *Meter {
	cfg = cfg.withDefaults()
	return &Meter{
		cfg:    cfg,
		ledger: ledger,
		clock:  time.Now,
		models: map[string]*ratioModel{},
		warned: map[int]bool{},
	}
}

// ContextWindow returns the configured context window in tokens (0835).
func (m *Meter) ContextWindow() int {
	return m.cfg.ContextWindow
}

// SetClock injects the clock used for day keys, idle detection and TTL. Tests
// use it; production keeps time.Now.
func (m *Meter) SetClock(f func() time.Time) {
	if f == nil {
		return
	}
	m.mu.Lock()
	m.clock = f
	m.mu.Unlock()
}

func (m *Meter) modelLocked(name string) *ratioModel {
	if name == "" {
		name = "unknown"
	}
	rm, ok := m.models[name]
	if !ok {
		rm = newRatioModel(m.cfg.DefaultRatio)
		m.models[name] = rm
	}
	return rm
}

// CountText estimates tokens for text with the default model's calibration.
func (m *Meter) CountText(text string) int {
	m.mu.Lock()
	rm := m.modelLocked("")
	m.mu.Unlock()
	return int(rm.forecast(textUnits(text)))
}

// Projected returns the predicted occupancy of the next request.
func (m *Meter) Projected(msgs []message.Message, model string) wfcore.Projection {
	units := messagesUnits(msgs, m.cfg.ImageTokens)

	m.mu.Lock()
	defer m.mu.Unlock()

	m.lastUnits = units
	m.lastValid = true

	rm := m.modelLocked(model)
	surface := uint64(maxFloat(units*rm.ratio, 0))
	p := wfcore.Projection{Window: uint64(m.cfg.ContextWindow)}
	if m.anchor != nil && !m.stale {
		p.UsageTokens = m.anchor.tokens
		p.SurfaceDelta = int64(surface) - int64(m.anchor.surface)
		tokens := int64(m.anchor.tokens) + p.SurfaceDelta
		if tokens < 0 {
			tokens = 0
		}
		p.Tokens = uint64(tokens)
		return p
	}
	p.Stale = true
	p.SurfaceDelta = int64(surface)
	p.Tokens = uint64(maxFloat(rm.forecast(units), 0))
	return p
}

// Prime sets the anchor from an exact provider count. The count is
// authoritative but not billed, so it never enters Usage.
func (m *Meter) Prime(tokens uint64, model string) wfcore.Projection {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tokens == 0 {
		return wfcore.Projection{Window: uint64(m.cfg.ContextWindow)}
	}
	rm := m.modelLocked(model)
	surface := uint64(maxFloat(m.lastUnits*rm.ratio, 0))
	m.anchor = &anchor{tokens: tokens, surface: surface}
	m.stale = false
	return wfcore.Projection{
		Tokens: tokens, UsageTokens: tokens, SurfaceDelta: 0,
		Window: uint64(m.cfg.ContextWindow),
	}
}

// WantsExact reports whether an exact count is worth one extra request.
func (m *Meter) WantsExact(p wfcore.Projection) bool {
	if m.cfg.CountTokens != "auto" || p.Window == 0 {
		return false
	}
	return p.Tokens*100 >= p.Window*uint64(m.cfg.CountTokensThresholdPct)
}

// Warnings returns the waterlines newly crossed by p. A waterline becomes
// eligible again after the projection drops below it.
func (m *Meter) Warnings(p wfcore.Projection) []wfcore.UsageWarning {
	if p.Window == 0 || p.Tokens == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	pct := int(p.Tokens * 100 / p.Window)
	var out []wfcore.UsageWarning
	for _, w := range m.cfg.WarnPct {
		switch {
		case pct < w:
			delete(m.warned, w)
		case !m.warned[w]:
			m.warned[w] = true
			out = append(out, wfcore.UsageWarning{Percent: w, Tokens: p.Tokens, Window: p.Window})
		}
	}
	return out
}

// Observe records one provider call. Only this path writes the session account
// and the ledger; estimates never do.
func (m *Meter) Observe(ctx context.Context, o wfcore.UsageObservation) error {
	u := Usage{
		Prompt:     uint64(o.Usage.InputTokens),
		Completion: uint64(o.Usage.OutputTokens),
		CacheRead:  uint64(o.Usage.CacheReadTokens),
		CacheWrite: uint64(o.Usage.CacheWriteTokens),
		Reasoning:  uint64(o.Usage.ReasoningTokens),
		CostSource: CostSourceMissing,
	}

	m.mu.Lock()
	now := m.clock()
	m.calls++
	if o.MainLoop {
		m.session.add(u)
	}
	if u.CostMicros != nil {
		m.spendMicros += *u.CostMicros
	} else {
		m.costMissing++
	}
	miss, next := classifyCache(cacheInput{
		prev:       m.cache,
		hasPrev:    m.hasCache,
		prompt:     u.Prompt,
		cacheRead:  u.CacheRead,
		cacheWrite: u.CacheWrite,
		model:      o.Model,
		at:         now,
		ttl:        time.Duration(m.cfg.CacheTTLSecs) * time.Second,
		noiseFloor: uint64(m.cfg.MissNoiseFloor),
	})
	m.cache, m.hasCache = next, true

	if o.MainLoop && m.lastValid {
		rm := m.modelLocked(o.Model)
		if m.cfg.Calibrate && m.lastUnits > 0 && u.Prompt > 0 {
			rm.observe(float64(u.Prompt), m.lastUnits, float64(m.cfg.ContextWindow))
		}
		// Prefer the provider's own total when it reports one (pi does this);
		// it covers reasoning and any framing the components omit.
		total := u.Prompt + u.Completion
		if o.Usage.TotalTokens > 0 {
			total = uint64(o.Usage.TotalTokens)
		}
		m.anchor = &anchor{tokens: total, surface: uint64(maxFloat(m.lastUnits*rm.ratio, 0))}
		m.stale = false
	}
	m.lastValid = false
	day := DayKey(now)
	model := o.Model
	side := o.Side
	main := o.MainLoop
	ledger := m.ledger
	m.mu.Unlock()

	if ledger == nil {
		return nil
	}
	return ledger.Record(ctx, day, model, u, main, side, miss)
}

// Usage returns the session account (main-loop calls only).
func (m *Meter) Usage() Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.session
}

// Budget reports WF4110 when the next request would exceed a configured cap.
func (m *Meter) Budget(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.cfg.Budget
	if b.MaxSessionInput > 0 && m.session.Prompt >= b.MaxSessionInput {
		return &wfcore.WFError{Code: wfcore.WF4110, Op: "budget_exceeded",
			Msg:  "session input token cap reached",
			Hint: "raise context.tokens.budget.max_session_input or start a new session"}
	}
	if b.MaxSessionOutput > 0 && m.session.Completion >= b.MaxSessionOutput {
		return &wfcore.WFError{Code: wfcore.WF4110, Op: "budget_exceeded",
			Msg:  "session output token cap reached",
			Hint: "raise context.tokens.budget.max_session_output or start a new session"}
	}
	if b.MaxSpendUSD > 0 {
		capMicros := uint64(b.MaxSpendUSD * 1_000_000)
		if m.spendMicros >= capMicros {
			return &wfcore.WFError{Code: wfcore.WF4110, Op: "budget_exceeded",
				Msg:  "session spend cap reached",
				Hint: "raise context.tokens.budget.max_spend_usd or start a new session"}
		}
		if m.costMissing > 0 {
			return &wfcore.WFError{Code: wfcore.WF4112, Op: "usage_ledger",
				Msg:  "spend budget is set but the provider reports no cost",
				Hint: "use max_session_input/max_session_output, or a provider that reports cost"}
		}
	}
	return nil
}

// NoteCompaction marks the next call as the first after a compaction, so a
// cache rebuild is attributed to Compaction. The usage anchor stays valid: the
// smaller surface is repriced on the next Projected.
func (m *Meter) NoteCompaction() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cache.afterCompaction = true
}

// Invalidate drops the projection anchor after a model switch, rewind or reset.
func (m *Meter) Invalidate(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.anchor = nil
	m.stale = true
	m.warned = map[int]bool{}
	if reason == "compaction" {
		m.cache.afterCompaction = true
	}
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
