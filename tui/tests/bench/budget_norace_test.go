//go:build !race

package bench_test

import "time"

// budgetScale is 1 without the race detector.
var budgetScale = time.Duration(1)
