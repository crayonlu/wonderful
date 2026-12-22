package wfworkflow_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
	"github.com/crayonlu/wonderful/internal/wfworkflow"
)

func diamond() wfworkflow.Def {
	return wfworkflow.Def{Name: "diamond", Nodes: []wfworkflow.Node{
		{ID: "root", Kind: wfworkflow.NodeAgent, Prompt: "start"},
		{ID: "a", Kind: wfworkflow.NodeAgent, Prompt: "a", Reads: []wfworkflow.NodeID{"root"}},
		{ID: "b", Kind: wfworkflow.NodeAgent, Prompt: "b", Reads: []wfworkflow.NodeID{"root"}},
		{ID: "join", Kind: wfworkflow.NodeAggregate, Reads: []wfworkflow.NodeID{"a", "b"}},
	}}
}

func TestValidateLayers(t *testing.T) {
	topo, err := wfworkflow.Validate(diamond())
	if err != nil {
		t.Fatal(err)
	}
	if len(topo.Layers) != 3 {
		t.Fatalf("layers = %v", topo.Layers)
	}
	if len(topo.Layers[1]) != 2 {
		t.Fatalf("middle layer = %v", topo.Layers[1])
	}
}

func TestCycleIsWF5201(t *testing.T) {
	def := wfworkflow.Def{Name: "cycle", Nodes: []wfworkflow.Node{
		{ID: "a", Kind: wfworkflow.NodeAgent, Reads: []wfworkflow.NodeID{"b"}},
		{ID: "b", Kind: wfworkflow.NodeAgent, Reads: []wfworkflow.NodeID{"a"}},
	}}
	_, err := wfworkflow.Validate(def)
	if wfcore.CodeOf(err) != wfcore.WF5201 {
		t.Fatalf("err = %v, want WF5201", err)
	}
}

func TestUnknownDependencyIsWF5202(t *testing.T) {
	def := wfworkflow.Def{Name: "bad", Nodes: []wfworkflow.Node{
		{ID: "a", Kind: wfworkflow.NodeAgent, Reads: []wfworkflow.NodeID{"missing"}},
	}}
	_, err := wfworkflow.Validate(def)
	if wfcore.CodeOf(err) != wfcore.WF5202 {
		t.Fatalf("err = %v, want WF5202", err)
	}
}

func TestParseRejectsNonAST(t *testing.T) {
	cases := []string{
		`{"name":"x","nodes":[{"id":"a","kind":"eval","prompt":"rm -rf"}]}`,
		`{"name":"x","nodes":[{"id":"a","kind":"agent","script":"while(true){}"}]}`,
		`{"name":"x","nodes":[]} trailing`,
	}
	for _, raw := range cases {
		if _, err := wfworkflow.Parse([]byte(raw)); wfcore.CodeOf(err) != wfcore.WF5203 {
			t.Fatalf("Parse(%s) = %v, want WF5203", raw, err)
		}
	}
	if _, err := wfworkflow.Parse([]byte(`{"name":"ok","nodes":[{"id":"a","kind":"agent","prompt":"p"}]}`)); err != nil {
		t.Fatalf("valid AST rejected: %v", err)
	}
}

// Same-layer nodes run concurrently; the aggregate sees both outputs.
func TestSameLayerRunsConcurrently(t *testing.T) {
	var mu sync.Mutex
	var active, peak int32
	agent := func(ctx context.Context, kind wfsubagent.Kind, name, prompt string) (string, error) {
		n := atomic.AddInt32(&active, 1)
		mu.Lock()
		if n > peak {
			peak = n
		}
		mu.Unlock()
		time.Sleep(40 * time.Millisecond)
		atomic.AddInt32(&active, -1)
		return name + "-out", nil
	}
	out, err := wfworkflow.New(wfworkflow.Options{MaxLayerWidth: 4}).Run(context.Background(), diamond(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if peak < 2 {
		t.Fatalf("peak concurrency = %d, want >= 2", peak)
	}
	join := out.State.Nodes["join"].Output
	if join != "a:\na-out\n\nb:\nb-out" {
		t.Fatalf("aggregate = %q", join)
	}
}

// Verifiers run as explore (read-only) and a missing verdict fails closed.
func TestVerifierReadOnlyAndFailClosed(t *testing.T) {
	var kind wfsubagent.Kind
	def := wfworkflow.Def{Name: "verify", Nodes: []wfworkflow.Node{
		{ID: "a", Kind: wfworkflow.NodeAgent, Prompt: "work"},
		{ID: "v", Kind: wfworkflow.NodeVerifier, Reads: []wfworkflow.NodeID{"a"}, Prompt: "check"},
	}}
	agent := func(_ context.Context, k wfsubagent.Kind, name, prompt string) (string, error) {
		if name == "v" {
			kind = k
			return `{"pass":true,"evidence":["ok"]}`, nil
		}
		return "done", nil
	}
	out, err := wfworkflow.New(wfworkflow.Options{}).Run(context.Background(), def, agent)
	if err != nil {
		t.Fatal(err)
	}
	if !kind.ReadOnly() {
		t.Fatalf("verifier kind = %s, want read-only", kind)
	}
	if !out.Passed {
		t.Fatal("passing verdict marked the workflow failed")
	}

	bad := func(context.Context, wfsubagent.Kind, string, string) (string, error) {
		return "looks fine to me", nil
	}
	out, err = wfworkflow.New(wfworkflow.Options{}).Run(context.Background(), def, bad)
	if wfcore.CodeOf(err) != wfcore.WF5205 {
		t.Fatalf("err = %v, want WF5205", err)
	}
	if out == nil || out.Passed {
		t.Fatalf("outcome = %+v, want failed", out)
	}
}

// Resume skips completed nodes; a modified graph is refused.
func TestResumeSkipsDoneAndRejectsTamperedGraph(t *testing.T) {
	dir := t.TempDir()
	eng := wfworkflow.New(wfworkflow.Options{StateDir: dir})
	var calls int32
	agent := func(context.Context, wfsubagent.Kind, string, string) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "ok", nil
	}
	def := diamond()
	if _, err := eng.Run(context.Background(), def, agent); err != nil {
		t.Fatal(err)
	}
	first := atomic.LoadInt32(&calls)
	if first != 3 { // root, a, b; join is aggregate
		t.Fatalf("first run calls = %d, want 3", first)
	}
	resumed, err := wfworkflow.New(wfworkflow.Options{StateDir: dir}).Resume(
		context.Background(), eng.StatePath(def), def, agent)
	if err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != first {
		t.Fatalf("resume re-ran nodes: %d -> %d", first, atomic.LoadInt32(&calls))
	}
	if !resumed.Passed {
		t.Fatal("resume outcome not passed")
	}

	tampered := def
	tampered.Nodes = append(append([]wfworkflow.Node(nil), def.Nodes...),
		wfworkflow.Node{ID: "extra", Kind: wfworkflow.NodeAgent, Prompt: "x"})
	_, err = wfworkflow.New(wfworkflow.Options{StateDir: dir}).Resume(
		context.Background(), eng.StatePath(def), tampered, agent)
	if wfcore.CodeOf(err) != wfcore.WF5204 {
		t.Fatalf("tampered resume = %v, want WF5204", err)
	}
}

// The same definition and outputs produce byte-identical state.
func TestStateIsDeterministic(t *testing.T) {
	agent := func(_ context.Context, _ wfsubagent.Kind, name, _ string) (string, error) {
		return name, nil
	}
	run := func() []byte {
		dir := t.TempDir()
		eng := wfworkflow.New(wfworkflow.Options{StateDir: dir})
		def := diamond()
		if _, err := eng.Run(context.Background(), def, agent); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(eng.StatePath(def))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first, second := run(), run()
	if string(first) != string(second) {
		t.Fatalf("state differs:\n%s\n%s", first, second)
	}
	var st wfworkflow.State
	if err := json.Unmarshal(first, &st); err != nil {
		t.Fatal(err)
	}
	if st.GraphHash != wfworkflow.GraphHash(diamond()) {
		t.Fatal("graph hash mismatch")
	}
}

// A failed node stops the layer and is reported as WF5206.
func TestNodeFailureIsWF5206(t *testing.T) {
	agent := func(context.Context, wfsubagent.Kind, string, string) (string, error) {
		return "", errors.New("boom")
	}
	_, err := wfworkflow.New(wfworkflow.Options{}).Run(context.Background(), diamond(), agent)
	if wfcore.CodeOf(err) != wfcore.WF5206 {
		t.Fatalf("err = %v, want WF5206", err)
	}
}

// BenchmarkLayerParallel8 measures one 8-wide layer with a 1ms agent.
func BenchmarkLayerParallel8(b *testing.B) {
	def := wfworkflow.Def{Name: "bench"}
	for i := 0; i < 8; i++ {
		def.Nodes = append(def.Nodes, wfworkflow.Node{
			ID: wfworkflow.NodeID(string(rune('a' + i))), Kind: wfworkflow.NodeAgent, Prompt: "p",
		})
	}
	agent := func(context.Context, wfsubagent.Kind, string, string) (string, error) {
		time.Sleep(time.Millisecond)
		return "ok", nil
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := wfworkflow.New(wfworkflow.Options{MaxLayerWidth: 8}).Run(context.Background(), def, agent); err != nil {
			b.Fatal(err)
		}
	}
}
