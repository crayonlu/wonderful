package tokens

import "time"

// Test-only exports. The cache classifier is internal state, so this file is
// the narrow seam the top-level test tree uses instead of testing unexported
// fields across packages.

// CacheStateForTest mirrors cacheState with exported fields.
type CacheStateForTest struct {
	Reported        bool
	CacheRead       uint64
	Prompt          uint64
	Model           string
	At              time.Time
	AfterCompaction bool
}

// CacheInputForTest mirrors cacheInput with exported fields.
type CacheInputForTest struct {
	Prompt          uint64
	CacheRead       uint64
	CacheWrite      uint64
	Model           string
	At              time.Time
	AfterCompaction bool
}

// ClassifyCacheForTest runs the classifier with the issue defaults for TTL and
// the noise floor.
func ClassifyCacheForTest(prev CacheStateForTest, hasPrev bool, in CacheInputForTest) (*Miss, CacheStateForTest) {
	ps := cacheState{
		reported:        prev.Reported,
		cacheRead:       prev.CacheRead,
		prompt:          prev.Prompt,
		model:           prev.Model,
		at:              prev.At,
		afterCompaction: prev.AfterCompaction || in.AfterCompaction,
	}
	miss, next := classifyCache(cacheInput{
		prev:       ps,
		hasPrev:    hasPrev,
		prompt:     in.Prompt,
		cacheRead:  in.CacheRead,
		cacheWrite: in.CacheWrite,
		model:      in.Model,
		at:         in.At,
		ttl:        300 * time.Second,
		noiseFloor: 1024,
	})
	return miss, CacheStateForTest{
		Reported:        next.reported,
		CacheRead:       next.cacheRead,
		Prompt:          next.prompt,
		Model:           next.model,
		At:              next.at,
		AfterCompaction: next.afterCompaction,
	}
}
