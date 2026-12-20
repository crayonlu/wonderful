package wfcore_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

func TestAllPluginKindsUniqueAndNonEmpty(t *testing.T) {
	kinds := wfcore.AllPluginKinds()
	seen := map[wfcore.PluginKind]bool{}
	for _, k := range kinds {
		if k == "" || seen[k] {
			t.Fatalf("bad or duplicate kind %q", k)
		}
		seen[k] = true
	}
	if !seen[wfcore.KindKernel] {
		t.Fatal("Kernel kind missing")
	}
}

func TestPresetNamesIncludeCorePresets(t *testing.T) {
	names := strings.Join(wfcore.PresetNames(), ",")
	for _, want := range []string{"minimal", "coding", "ci", "sdk"} {
		if !strings.Contains(names, want) {
			t.Fatalf("presets %q missing %s", names, want)
		}
	}
}

func TestPluginCtxIdentityAndProvideGet(t *testing.T) {
	wfcore.ResetRegistryForTest()
	var gotID wfcore.PluginID
	var gotFeatures wfcore.CapabilityMask
	var gotValue int
	var gotOK bool
	registerFake(wfcore.PluginMeta{ID: "x.ctx", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI, Features: wfcore.CapFSRead},
		func(cx *wfcore.PluginCtx) error {
			gotID = cx.ID()
			gotFeatures = cx.Features()
			wfcore.Provide[int](cx, 42)
			gotValue, gotOK = wfcore.Get[int](cx)
			return nil
		}, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.ctx"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Instantiate(); err != nil {
		t.Fatal(err)
	}
	if gotID != "x.ctx" || gotFeatures != wfcore.CapFSRead || !gotOK || gotValue != 42 {
		t.Fatalf("ctx accessors wrong: id=%q features=%v ok=%v value=%d", gotID, gotFeatures, gotOK, gotValue)
	}
}

func TestAllCapabilityMethodsGateByFeatures(t *testing.T) {
	cases := []struct {
		name string
		bit  wfcore.CapabilityMask
		call func(*wfcore.PluginCtx) error
	}{
		{"fs_read", wfcore.CapFSRead, (*wfcore.PluginCtx).FSRead},
		{"fs_write", wfcore.CapFSWrite, (*wfcore.PluginCtx).FSWrite},
		{"net_egress", wfcore.CapNetEgress, (*wfcore.PluginCtx).Net},
		{"proc_spawn", wfcore.CapProcSpawn, (*wfcore.PluginCtx).ProcSpawn},
		{"secrets", wfcore.CapSecrets, (*wfcore.PluginCtx).Secrets},
		{"remote_model", wfcore.CapRemoteModel, (*wfcore.PluginCtx).RemoteModel},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wfcore.ResetRegistryForTest()
			var got error
			registerFake(wfcore.PluginMeta{ID: "x.cap", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI},
				func(cx *wfcore.PluginCtx) error { got = c.call(cx); return nil }, nil)
			g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.cap"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.Instantiate(); err != nil {
				t.Fatal(err)
			}
			if wfcore.CodeOf(got) != wfcore.WF1007 {
				t.Fatalf("undeclared %s: want WF1007, got %v", c.name, got)
			}

			wfcore.ResetRegistryForTest()
			var allowed error
			registerFake(wfcore.PluginMeta{ID: "x.capok", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI, Features: c.bit},
				func(cx *wfcore.PluginCtx) error { allowed = c.call(cx); return nil }, nil)
			g2, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.capok"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g2.Instantiate(); err != nil {
				t.Fatal(err)
			}
			if allowed != nil {
				t.Fatalf("declared %s: %v", c.name, allowed)
			}
		})
	}
}

func TestRunningShutdownIsReverseAndIdempotent(t *testing.T) {
	wfcore.ResetRegistryForTest()
	var seq []string
	registerFake(wfcore.PluginMeta{ID: "x.sone", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI},
		func(*wfcore.PluginCtx) error { seq = append(seq, "init one"); return nil }, func() { seq = append(seq, "shutdown one") })
	registerFake(wfcore.PluginMeta{ID: "x.stwo", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI},
		func(*wfcore.PluginCtx) error { seq = append(seq, "init two"); return nil }, func() { seq = append(seq, "shutdown two") })
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.sone", "x.stwo"}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	if r.Ctx("x.sone") == nil {
		t.Fatal("Ctx(x.sone) nil")
	}
	r.Shutdown()
	r.Shutdown()
	got := strings.Join(seq, ",")
	if got != "init one,init two,shutdown two,shutdown one" {
		t.Fatalf("shutdown order/once wrong: %q", got)
	}
}

func TestDisableAndKernelAlwaysPresent(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.toggle", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}, nil, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{
		Enable: []wfcore.PluginID{"x.toggle"}, Disable: []wfcore.PluginID{"x.toggle", wfcore.CoreRegistryID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if g.NodeCount() != 1 || g.Order()[0] != wfcore.CoreRegistryID {
		t.Fatalf("disable/kernel rule wrong: %v", g.Order())
	}
}

func TestUnavailablePresetPluginIsWF1005(t *testing.T) {
	wfcore.ResetRegistryForTest()
	_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "coding"})
	if wfcore.CodeOf(err) != wfcore.WF1005 {
		t.Fatalf("unbuilt preset plugin: want WF1005, got %v", err)
	}
}

func TestUnknownPresetIsWF1001(t *testing.T) {
	wfcore.ResetRegistryForTest()
	_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "nope"})
	if wfcore.CodeOf(err) != wfcore.WF1001 {
		t.Fatalf("unknown preset: want WF1001, got %v", err)
	}
}

func TestRegisterDuplicatePanics(t *testing.T) {
	wfcore.ResetRegistryForTest()
	meta := wfcore.PluginMeta{ID: "x.dup", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}
	registerFake(meta, nil, nil)
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate Register must panic")
		}
	}()
	registerFake(meta, nil, nil)
}

func TestManifestDeepCopyWithDoesNotMutate(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.deep", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}, nil, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.deep"}})
	if err != nil {
		t.Fatal(err)
	}
	m := g.Manifest()
	for i := range m.Nodes {
		if m.Nodes[i].ID == "x.deep" {
			m.Nodes[i].Version = "hacked"
		}
	}
	orig, _ := g.ManifestJSON()
	if strings.Contains(string(orig), "hacked") {
		t.Fatal("Manifest() exposes mutable internal slices")
	}
}

func TestPluginCtxServicesAreSharedWithinRunning(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.provider", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI},
		func(cx *wfcore.PluginCtx) error { wfcore.Provide[string](cx, "hello"); return nil }, nil)
	var got string
	var ok bool
	registerFake(wfcore.PluginMeta{ID: "x.consumer", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.provider"}},
		func(cx *wfcore.PluginCtx) error { got, ok = wfcore.Get[string](cx); return nil }, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.provider", "x.consumer"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Instantiate(); err != nil {
		t.Fatal(err)
	}
	if !ok || got != "hello" {
		t.Fatalf("shared service not visible: ok=%v got=%q", ok, got)
	}
}
