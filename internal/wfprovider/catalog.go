package wfprovider

import "github.com/crayonlu/wonderful/internal/wfcore/message"

// ModelSpec is one entry in the static, date-stamped model catalog.
type ModelSpec struct {
	ID        string             `json:"id"`
	Wire      message.WireFormat `json:"wire"`
	RetiredAt *string            `json:"retired_at,omitempty"`
	Reason    string             `json:"reason,omitempty"`
}

// ModelCatalogSnapshot is the exportable catalog (wf models --json).
type ModelCatalogSnapshot struct {
	Date   string      `json:"date"`
	Models []ModelSpec `json:"models"`
}

// catalogModels is the compiled-in snapshot. 0002 config and the live harness
// extend it; the retired marker makes a retired model WF2005.
var bootstrapCatalogModels = []ModelSpec{
	{ID: "qiniu/conatus-free", Wire: message.WireOpenAIChatCompletions},
}

var catalogModels = append([]ModelSpec(nil), bootstrapCatalogModels...)

// SetCatalogForTest replaces the catalog (tests only).
func SetCatalogForTest(models []ModelSpec) {
	catalogModels = append([]ModelSpec(nil), models...)
}

// ResetCatalogForTest restores the bootstrap catalog (tests only).
func ResetCatalogForTest() {
	catalogModels = append([]ModelSpec(nil), bootstrapCatalogModels...)
}

// CatalogSnapshot returns a copy of the compiled catalog.
func CatalogSnapshot() ModelCatalogSnapshot {
	out := append([]ModelSpec(nil), catalogModels...)
	return ModelCatalogSnapshot{Date: "2026-12-21", Models: out}
}

// IsRetired reports whether a model id is retired.
func IsRetired(id string) (ModelSpec, bool) {
	for _, m := range catalogModels {
		if m.ID == id {
			if m.RetiredAt != nil {
				return m, true
			}
			return m, false
		}
	}
	return ModelSpec{}, false
}
