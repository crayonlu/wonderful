package wfcore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// --- test doubles -------------------------------------------------------------

type fakePlugin struct {
	meta     wfcore.PluginMeta
	init     func(*wfcore.PluginCtx) error
	shutdown func()
}

func (p *fakePlugin) Meta() wfcore.PluginMeta { return p.meta }
func (p *fakePlugin) Init(cx *wfcore.PluginCtx) error {
	if p.init != nil {
		return p.init(cx)
	}
	return nil
}
func (p *fakePlugin) Shutdown() {
	if p.shutdown != nil {
		p.shutdown()
	}
}

func registerFake(meta wfcore.PluginMeta, init func(*wfcore.PluginCtx) error, shutdown func()) {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return meta },
		New:  func() wfcore.Plugin { return &fakePlugin{meta: meta, init: init, shutdown: shutdown} },
	})
}

func mustErr(t *testing.T, err error) *wfcore.WFError {
	t.Helper()
	if err == nil {
		t.Fatal("want an error, got nil")
	}
	var wfe *wfcore.WFError
	if !errors.As(err, &wfe) {
		t.Fatalf("want *wfcore.WFError, got %T: %v", err, err)
	}
	return wfe
}

// --- registry / resolve tests -------------------------------------------------

func TestUnknownEnabledIsWF1001(t *testing.T) {
	wfcore.ResetRegistryForTest()
	_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"no.such.plugin"}})
	wfe := mustErr(t, err)
	if wfe.Code != wfcore.WF1001 {
		t.Fatalf("code = %s, want WF1001", wfe.Code)
	}
	if !strings.Contains(err.Error(), "WF1001") || !strings.Contains(err.Error(), "wf plugins list") {
		t.Fatalf("error must carry WF1001 and hint: %v", err)
	}
}

func TestMissingDependencyIsWF1002AndSuggests(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.needs", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.dep"}}, nil, nil)
	_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.needs"}})
	wfe := mustErr(t, err)
	if wfe.Code != wfcore.WF1002 {
		t.Fatalf("code = %s, want WF1002", wfe.Code)
	}
	if !strings.Contains(err.Error(), "x.dep") || !strings.Contains(err.Error(), "enable") {
		t.Fatalf("missing dependency message must name the dep and hint: %v", err)
	}
	// Enabling the dependency fixes it.
	registerFake(wfcore.PluginMeta{ID: "x.dep", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI}, nil, nil)
	if _, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.needs", "x.dep"}}); err != nil {
		t.Fatalf("resolved graph after adding dep: %v", err)
	}
}

func TestRequiresOptionalMissingRecorded(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.optuser", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI,
		RequiresOptional: []wfcore.PluginID{"x.optional"}}, nil, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.optuser"}})
	if err != nil {
		t.Fatalf("optional missing must not fail: %v", err)
	}
	found := false
	for _, id := range g.Manifest().MissingOptional {
		if id == "x.optional" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing_optional does not record x.optional: %+v", g.Manifest().MissingOptional)
	}
}

func TestDependencyCycleIsWF1004(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.a", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.b"}}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.b", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI, Requires: []wfcore.PluginID{"x.a"}}, nil, nil)
	_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.a", "x.b"}})
	wfe := mustErr(t, err)
	if wfe.Code != wfcore.WF1004 {
		t.Fatalf("code = %s, want WF1004", wfe.Code)
	}
	if len(wfe.Cycle) == 0 || !strings.Contains(err.Error(), "x.a") || !strings.Contains(err.Error(), "x.b") {
		t.Fatalf("cycle list missing: %v", err)
	}
}

func TestCapabilityConflictIsWF1003(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.p1", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.p2", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI}, nil, nil)
	_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.p1", "x.p2"}})
	if got := wfcore.CodeOf(err); got != wfcore.WF1003 {
		t.Fatalf("code = %s, want WF1003 (%v)", got, err)
	}

	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.p1", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI, Default: true}, nil, nil)
	registerFake(wfcore.PluginMeta{ID: "x.p2", Version: "1.0.0", Kind: wfcore.KindProvider, ABI: wfcore.PluginABI}, nil, nil)
	if _, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.p1", "x.p2"}}); err != nil {
		t.Fatalf("one Default should resolve: %v", err)
	}
}

func TestPluginABIMismatchIsWF1005(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.old", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI + 1}, nil, nil)
	_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.old"}})
	wfe := mustErr(t, err)
	if wfe.Code != wfcore.WF1005 || !strings.Contains(err.Error(), "plugin_abi_mismatch") {
		t.Fatalf("want WF1005 plugin_abi_mismatch, got %v", err)
	}
}

func TestInitFailureRollsBackInReverseOrder(t *testing.T) {
	wfcore.ResetRegistryForTest()
	var events []string
	kinds := map[string]wfcore.PluginKind{"x.a": wfcore.KindTool, "x.b": wfcore.KindProvider, "x.c": wfcore.KindScheduler}
	mk := func(id string, req []wfcore.PluginID, init func() error) wfcore.PluginMeta {
		return wfcore.PluginMeta{ID: wfcore.PluginID(id), Version: "1.0.0", Kind: kinds[id], ABI: wfcore.PluginABI, Requires: req}
	}
	registerFake(mk("x.a", nil, nil), func(*wfcore.PluginCtx) error { events = append(events, "init x.a"); return nil }, func() { events = append(events, "shutdown x.a") })
	registerFake(mk("x.b", []wfcore.PluginID{"x.a"}, nil), func(*wfcore.PluginCtx) error { events = append(events, "init x.b"); return nil }, func() { events = append(events, "shutdown x.b") })
	registerFake(mk("x.c", []wfcore.PluginID{"x.b"}, nil), func(*wfcore.PluginCtx) error { events = append(events, "init x.c"); return errors.New("boom") }, func() { events = append(events, "shutdown x.c") })

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.a", "x.b", "x.c"}})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := g.Instantiate(); wfcore.CodeOf(err) != wfcore.WF1006 {
		t.Fatalf("want WF1006, got %v", err)
	}
	want := "init x.a,init x.b,init x.c,shutdown x.b,shutdown x.a"
	if got := strings.Join(events, ","); got != want {
		t.Fatalf("rollback order = %q, want %q", got, want)
	}
}

func TestPluginPanicInInitIsCaughtAsWF1006(t *testing.T) {
	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.panic", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI},
		func(*wfcore.PluginCtx) error { panic("boom") }, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.panic"}})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := g.Instantiate(); wfcore.CodeOf(err) != wfcore.WF1006 {
		t.Fatalf("want WF1006 after panic, got %v", err)
	}
}

func TestCapabilityMaskDeniesUndeclaredFeature(t *testing.T) {
	wfcore.ResetRegistryForTest()
	var gotWrite, gotSpawn error
	registerFake(wfcore.PluginMeta{ID: "x.nofeatures", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI},
		func(cx *wfcore.PluginCtx) error {
			gotWrite = cx.FSWrite()
			gotSpawn = cx.ProcSpawn()
			return nil
		}, nil)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.nofeatures"}})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := g.Instantiate(); err != nil {
		t.Fatalf("instantiate: %v", err)
	}
	if wfcore.CodeOf(gotWrite) != wfcore.WF1007 || wfcore.CodeOf(gotSpawn) != wfcore.WF1007 {
		t.Fatalf("want WF1007 for both; got %v / %v", gotWrite, gotSpawn)
	}

	wfcore.ResetRegistryForTest()
	registerFake(wfcore.PluginMeta{ID: "x.canwrite", Version: "1.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI,
		Features: wfcore.CapFSWrite},
		func(cx *wfcore.PluginCtx) error { return cx.FSWrite() }, nil)
	g2, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"x.canwrite"}})
	if err != nil {
		t.Fatalf("resolve2: %v", err)
	}
	if _, err := g2.Instantiate(); err != nil {
		t.Fatalf("declared capability must pass: %v", err)
	}
}
