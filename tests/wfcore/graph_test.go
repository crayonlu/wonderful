package wfcore_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

func TestInventoryCollectsWithoutIO(t *testing.T) {
	wfcore.ResetRegistryForTest()
	metas := wfcore.RegisteredMeta()
	if len(metas) != 1 || metas[0].ID != wfcore.CoreRegistryID {
		t.Fatalf("fresh registry = %+v, want only core.registry", metas)
	}
	if metas[0].Kind != wfcore.KindKernel {
		t.Fatalf("core.registry must be KindKernel, got %s", metas[0].Kind)
	}
}

func TestTopoSortIsDeterministicOnTies(t *testing.T) {
	wfcore.ResetRegistryForTest()
	// three independent plugins of distinct kinds: same layer, tie broken by id.
	registerFake(wfcore.PluginMeta{ID: "x.cc", Version: "1.0.0", Kind: wfcore.KindScheduler, ABI: wfcore.PluginABI}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.aa", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.bb", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI}, nil, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.cc", "x.aa", "x.bb"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []wfcore.PluginID{wfcore.CoreRegistryID, "x.aa", "x.bb", "x.cc"}
	if !reflect.DeepEqual(g.Order(), want) {
		t.Fatalf("order = %v, want %v", g.Order(), want)
	}
}

func TestManifestIsOrderIndependent(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.root", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.left", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.root"}}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.right", Version: "1.0.0", Kind: wfcore.KindScheduler, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.root"}}, nil, nil)

	orderA := []wfcore.PluginID{"x.right", "x.root", "x.left"}
	orderB := []wfcore.PluginID{"x.left", "x.right", "x.root"}
	ga, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: orderA})
	if err != nil {
		t.Fatal(err)
	}
	gb, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: orderB})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := ga.ManifestJSON()
	b, _ := gb.ManifestJSON()
	if string(a) != string(b) {
		t.Fatalf("manifest depends on enable order:\n%s\n%s", a, b)
	}
}

func TestManifestRoundtripStable(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.r", Version: "1.2.3", Kind: wfcore.KindTool, ABI: wfcore.PluginABI, Features: wfcore.CapFSRead}, nil, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.r"}})
	if err != nil {
		t.Fatal(err)
	}
	raw := g.Manifest()
	b1, _ := json.Marshal(raw)
	var back wfcore.GraphManifest
	if err := json.Unmarshal(b1, &back); err != nil {
		t.Fatal(err)
	}
	b2, _ := json.Marshal(back)
	if string(b1) != string(b2) {
		t.Fatalf("manifest roundtrip not stable: %s vs %s", b1, b2)
	}
	if back.Schema != "wf.plugins.v1" || back.ABI != wfcore.PluginABI {
		t.Fatalf("manifest header wrong: %+v", back)
	}
}

func TestGraphFreezesBeforeFirstToken(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.freeze", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}, nil, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.freeze"}})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := g.ManifestJSON()
	if _, err := g.Instantiate(); err != nil {
		t.Fatal(err)
	}
	after, _ := g.ManifestJSON()
	if string(before) != string(after) {
		t.Fatalf("manifest changed after Instantiate")
	}
}

func TestEveryResolvedGraphIsTopoValid(t *testing.T) {
	// A tiny DAG: a,b roots; c needs a,b; d needs c. Every order of enable must
	// produce a topo-valid order: every node appears after all its Requires.
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.a", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.b", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.c", Version: "1.0.0", Kind: wfcore.KindScheduler, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.a", "x.b"}}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.d", Version: "1.0.0", Kind: wfcore.KindWorkflowEngine, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.c"}}, nil, nil)
	base := []wfcore.PluginID{"x.a", "x.b", "x.c", "x.d"}
	for _, p := range permutations(base) {
		g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: p})
		if err != nil {
			t.Fatalf("order %v: %v", p, err)
		}
		pos := map[wfcore.PluginID]int{}
		for i, id := range g.Order() {
			pos[id] = i
		}
		for _, n := range g.Manifest().Nodes {
			for _, req := range n.Requires {
				if pos[req] >= pos[n.ID] {
					t.Fatalf("order %v not topo: %s before %s", p, n.ID, req)
				}
			}
		}
	}
}

func permutations(in []wfcore.PluginID) [][]wfcore.PluginID {
	var out [][]wfcore.PluginID
	a := append([]wfcore.PluginID(nil), in...)
	var rec func(i int)
	rec = func(i int) {
		if i == len(a) {
			out = append(out, append([]wfcore.PluginID(nil), a...))
			return
		}
		for j := i; j < len(a); j++ {
			a[i], a[j] = a[j], a[i]
			rec(i + 1)
			a[i], a[j] = a[j], a[i]
		}
	}
	rec(0)
	return out
}
