package tokens

import "time"

// MissKind attributes a cache miss to one cause (issue 0201).
type MissKind string

const (
	MissColdStart     MissKind = "cold_start"
	MissPrefixChanged MissKind = "prefix_changed"
	MissCompaction    MissKind = "compaction"
	MissModelSwitch   MissKind = "model_switch"
	MissIdle          MissKind = "idle"
	MissUnknown       MissKind = "unknown"
)

// Miss is one attributed cache miss.
type Miss struct {
	Kind         MissKind
	Tokens       uint64
	Idle         time.Duration
	ModelChanged bool
}

// cacheState is the previous call's cache signal for one conversation+model.
type cacheState struct {
	reported  bool // the provider has ever reported cache counters
	cacheRead uint64
	prompt    uint64
	model     string
	at        time.Time
	// afterCompaction is set by Invalidate("compaction"): the first call after
	// a compaction is expected to rebuild the cache.
	afterCompaction bool
}

type cacheInput struct {
	prev    cacheState
	hasPrev bool

	prompt     uint64
	cacheRead  uint64
	cacheWrite uint64
	model      string
	at         time.Time
	ttl        time.Duration
	noiseFloor uint64
}

// classifyCache returns the attributed miss, if any, and the next state.
func classifyCache(in cacheInput) (*Miss, cacheState) {
	next := cacheState{
		reported:  in.prev.reported || in.cacheRead > 0 || in.cacheWrite > 0,
		cacheRead: in.cacheRead,
		prompt:    in.prompt,
		model:     in.model,
		at:        in.at,
	}

	missed := func(n uint64) *Miss {
		if n < in.noiseFloor {
			return nil
		}
		return &Miss{Tokens: n, Idle: in.at.Sub(in.prev.at), ModelChanged: in.prev.model != "" && in.prev.model != in.model}
	}

	if !in.hasPrev {
		// Nothing can be attributed without a prior signal: a first call may be
		// a cold cache or the provider may not report cache counters at all.
		// Only a reported counter makes later drops meaningful.
		return nil, next
	}

	// A model switch changes the prefix family; it wins over compaction.
	if in.prev.model != "" && in.prev.model != in.model {
		m := missed(in.prompt - min(in.cacheRead, in.prompt))
		if m != nil {
			m.Kind = MissModelSwitch
			return m, next
		}
		next.afterCompaction = false
		return nil, next
	}
	if in.prev.afterCompaction {
		next.afterCompaction = false
		m := missed(in.prompt - min(in.cacheRead, in.prompt))
		if m != nil {
			m.Kind = MissCompaction
			return m, next
		}
		return nil, next
	}
	if idle := in.at.Sub(in.prev.at); in.ttl > 0 && idle >= in.ttl {
		m := missed(in.prompt - min(in.cacheRead, in.prompt))
		if m != nil {
			m.Kind = MissIdle
			return m, next
		}
		return nil, next
	}
	// The provider must have reported cache before a drop means anything.
	if in.prev.reported && in.cacheRead < in.prev.cacheRead {
		m := missed(in.prev.cacheRead - in.cacheRead)
		if m != nil {
			m.Kind = MissPrefixChanged
			return m, next
		}
	}
	return nil, next
}

func min(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}
