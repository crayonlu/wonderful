// wf — the wonderful harness entry point.
//
// This is the bootstrap CLI. The plugin registry lives in internal/wfcore;
// capability plugins and the turn engine are tracked as issues under issues/.
package main

import (
	"os"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfrun"
)

func main() {
	wfcli.HeadlessRun = wfrun.Run
	os.Exit(wfcli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
