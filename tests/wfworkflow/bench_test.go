package wfworkflow_test

import (
	"context"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfsubagent"
	"github.com/crayonlu/wonderful/internal/wfworkflow"
)

func fanout(n int) wfworkflow.Def {
	nodes := make([]wfworkflow.Node, 0, n)
	for i := 0; i < n; i++ {
		nodes = append(nodes, wfworkflow.Node{
			ID: wfworkflow.NodeID(string(rune('a' + i))), Kind: wfworkflow.NodeAgent, Prompt: "work",
		})
	}
	return wfworkflow.Def{Name: "fanout", Nodes: nodes}
}

func benchRun(b *testing.B, width int) {
	def := fanout(8)
	agent := func(context.Context, wfsubagent.Kind, string, string) (string, error) {
		time.Sleep(time.Millisecond)
		return "ok", nil
	}
	eng := wfworkflow.New(wfworkflow.Options{MaxLayerWidth: width})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := eng.Run(context.Background(), def, agent); err != nil {
			b.Fatal(err)
		}
	}
}

// Serial baseline for the same-layer speedup measurement.
func BenchmarkWorkflowSerial(b *testing.B) { benchRun(b, 1) }

// Eight same-layer nodes with the default width.
func BenchmarkWorkflowParallel8(b *testing.B) { benchRun(b, 8) }
