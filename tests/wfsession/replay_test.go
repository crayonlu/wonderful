package wfsession_test

import (
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsession"
)

func TestReplayRefusesUnreproducibleGraph(t *testing.T) {
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{})
	if err != nil {
		t.Fatal(err)
	}
	h := wfsession.NewHeader(g.Manifest())
	if err := wfsession.ReplayGuard(h, g.Manifest()); err != nil {
		t.Fatalf("same graph must replay: %v", err)
	}
	changed := g.Manifest()
	changed.Nodes = append([]wfcore.GraphNode(nil), changed.Nodes...)
	changed.Nodes[0].Version = "9.9.9"
	if err := wfsession.ReplayGuard(h, changed); wfcore.CodeOf(err) != wfcore.WF7001 {
		t.Fatalf("want WF7001 on changed graph, got %v", err)
	}
}
