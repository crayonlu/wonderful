package tokens

import (
	"sort"
)

// ratioModel learns tokens per weighted byte and a fixed per-request overhead
// for one model. It follows the local prior in pi-go §2.1.1: median of the last
// eight samples, an EMA over the medians, a ratio clipped to [0.05, 1.0] and an
// overhead clipped to half the context window.
type ratioModel struct {
	samples []float64 // tokens per weighted byte, most recent last
	ratio   float64   // current tokens per weighted byte
	seeded  bool

	overhead float64
}

const (
	ratioMin    = 0.05
	ratioMax    = 1.0
	sampleCount = 8
	emaAlpha    = 0.3
)

func newRatioModel(ratio float64) *ratioModel {
	if ratio < ratioMin {
		ratio = ratioMin
	}
	if ratio > ratioMax {
		ratio = ratioMax
	}
	return &ratioModel{ratio: ratio}
}

// observe folds one provider sample into the model. actual is the provider
// prompt token count and units is the estimator's weighted byte count.
func (r *ratioModel) observe(actual, units, window float64) {
	if units <= 0 {
		return
	}
	s := actual / units
	if s < ratioMin {
		s = ratioMin
	}
	if s > ratioMax {
		s = ratioMax
	}
	r.samples = append(r.samples, s)
	if len(r.samples) > sampleCount {
		r.samples = r.samples[len(r.samples)-sampleCount:]
	}
	median := medianOf(r.samples)
	if !r.seeded {
		r.ratio = median
		r.seeded = true
	} else {
		r.ratio = emaAlpha*median + (1-emaAlpha)*r.ratio
	}
	r.ratio = clamp(r.ratio, ratioMin, ratioMax)

	// Overhead absorbs the fixed cost of system framing and tool schemas that
	// the estimator cannot see.
	next := actual - units*r.ratio
	if next < 0 {
		next = 0
	}
	if max := 0.5 * window; max > 0 && next > max {
		next = max
	}
	r.overhead = 0.3*next + 0.7*r.overhead
}

// forecast returns the estimated token count for units.
func (r *ratioModel) forecast(units float64) float64 {
	if units <= 0 {
		return 0
	}
	return units*r.ratio + r.overhead
}

func medianOf(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	cp := append([]float64(nil), xs...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 0 {
		return (cp[mid-1] + cp[mid]) / 2
	}
	return cp[mid]
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
