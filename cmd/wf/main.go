// wf — the wonderful harness entry point.
//
// This is a bootstrap stub. The real CLI, plugin registry, and turn engine are
// specified under docs/ and tracked as issues under issues/. Keeping a
// compilable binary here ensures CI has a build target from commit one.
package main

import (
	"fmt"

	"github.com/crayonlu/wonderful/internal/wf"
)

func main() {
	fmt.Printf("wonderful %s — bootstrap stub. See docs/ and issues/.\n", wf.Version)
}
