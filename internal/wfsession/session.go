// Package wfsession holds session-log primitives. Issue 0001 only adds the
// header/replay guard needed by the registry AC; the full store is issue 0105.
package wfsession

import (
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// HeaderSchema is the versioned session header schema.
const HeaderSchema = "wf.session.v1"

// Header is the first record of every session: it records the frozen plugin graph
// (id + version + abi) that produced the log.
type Header struct {
	Schema string               `json:"schema"`
	Graph  wfcore.GraphManifest `json:"graph"`
}

// NewHeader records a frozen graph in a session header.
func NewHeader(g wfcore.GraphManifest) Header {
	return Header{Schema: HeaderSchema, Graph: g}
}

// ReplayGuard compares the graph recorded in a session header with the graph the
// current binary+config resolves. If they differ, replay refuses with WF7001
// instead of silently diverging.
func ReplayGuard(h Header, current wfcore.GraphManifest) error {
	a, _ := json.Marshal(h.Graph)
	b, _ := json.Marshal(current)
	if string(a) == string(b) {
		return nil
	}
	return &wfcore.WFError{
		Code: wfcore.WF7001,
		Op:   "replay_graph_unreproducible",
		Msg:  "session was produced by a different plugin graph than this binary+config resolves",
		Hint: "run the binary/plugin graph recorded in the session header, or start a new session",
	}
}
