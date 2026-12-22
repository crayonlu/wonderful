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

	// lastUnits/lastCount describe the projection the engine used for the
	// request that is now being observed, so calibration compares like values.
	lastUnits float64
	lastCount int
}

type anchor struct {
	after      int
	prompt     uint64
	completion uint64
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
	m.lastCount = len(msgs)

	rm := m.modelLocked(model)
	p := wfcore.Projection{Window: uint64(m.cfg.ContextWindow)}
	if m.anchor != nil && !m.stale && m.anchor.after <= len(msgs) {
		tail := messagesUnits(msgs[m.anchor.after:], m.cfg.ImageTokens)
		p.UsageTokens = m.anchor.prompt + m.anchor.completion
		p.TrailingEst = uint64(maxFloat(rm.forecast(tail), 0))
		p.Tokens = p.UsageTokens + p.TrailingEst
		return p
	}
	p.Stale = true
	p.TrailingEst = uint64(maxFloat(rm.forecast(units), 0))
	p.Tokens = p.TrailingEst
	return p
}

// Warnings returns the waterlines newly crossed by p.
func (m *Meter) Warnings(p wfcore.Projection) []wfcore.UsageWarning {
	if p.Window == 0 || p.Tokens == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	pct := int(p.Tokens * 100 / p.Window)
	var out []wfcore.UsageWarning
	for _, w := range m.cfg.WarnPct {
		if pct >= w && !m.warned[w] {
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

	if o.MainLoop {
		m.anchor = &anchor{after: m.lastCount, prompt: u.Prompt, completion: u.Completion}
		m.stale = false
		if m.cfg.Calibrate && m.lastUnits > 0 && u.Prompt > 0 {
			m.modelLocked(o.Model).observe(float64(u.Prompt), m.lastUnits, float64(m.cfg.ContextWindow))
		}
	}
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

// Invalidate drops the projection anchor.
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
