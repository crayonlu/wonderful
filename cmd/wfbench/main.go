// wfbench runs the reproducible benchmark harness (issue 1002).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/crayonlu/wonderful/internal/wfbench"
)

func main() {
	binary := flag.String("binary", "", "path to the wf binary")
	out := flag.String("out", "", "result JSON path")
	runs := flag.Int("runs", 10, "number of samples")
	flag.Parse()
	if *binary == "" {
		fmt.Fprintln(os.Stderr, "wfbench: --binary is required")
		os.Exit(2)
	}
	res, err := wfbench.Run(context.Background(), wfbench.Options{Binary: *binary, Out: *out, Runs: *runs})
	if err != nil {
		fmt.Fprintln(os.Stderr, "wfbench:", err)
		os.Exit(1)
	}
	if err := res.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "wfbench: invalid result:", err)
		os.Exit(1)
	}
	if *out == "" {
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
	}
}
