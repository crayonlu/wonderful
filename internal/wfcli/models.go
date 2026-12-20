package wfcli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func cmdModels(args []string, stdout io.Writer) int {
	jsonOut := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		}
	}
	snap := wfprovider.CatalogSnapshot()
	if jsonOut {
		b, _ := json.MarshalIndent(snap, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	fmt.Fprintf(stdout, "catalog %s\n", snap.Date)
	for _, m := range snap.Models {
		state := "active"
		if m.RetiredAt != nil {
			state = "retired"
		}
		fmt.Fprintf(stdout, "%-28s %-20s %s\n", m.ID, m.Wire, state)
	}
	return 0
}
