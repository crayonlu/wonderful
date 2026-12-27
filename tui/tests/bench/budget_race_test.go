//go:build race

package bench_test

import "time"

// budgetScale widens the CI gate under the race detector (instrumentation and
// shared CI runners add large constant overhead). The advertised budget is the
// non-race value.
var budgetScale = time.Duration(25)
