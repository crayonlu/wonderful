package wfaudit_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const golden = "tests/testdata/plugins.golden"

func inventory() []string {
	metas := wfcore.RegisteredMeta()
	out := make([]string, 0, len(metas))
	for _, m := range metas {
		out = append(out, fmt.Sprintf("%s|%s|%s|abi=%d|features=%s|requires=%s",
			m.ID, m.Kind, m.Version, m.ABI, strings.Join(m.Features.Names(), ","),
			strings.Join(ids(m.Requires), ",")))
	}
	sort.Strings(out)
	return out
}

func ids(in []wfcore.PluginID) []string {
	out := make([]string, len(in))
	for i, id := range in {
		out[i] = string(id)
	}
	return out
}

// BF-D6.5: the built-in set is a reviewed inventory. Changing it requires
// updating the golden file in the same commit.
func TestBuiltinInventoryIsAudited(t *testing.T) {
	got := inventory()
	path := filepath.Join("..", "..", golden)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v (run UPDATE_GOLDEN=1 go test ./tests/wfaudit)", err)
	}
	wantLines := strings.Split(strings.TrimSpace(string(want)), "\n")
	if strings.Join(got, "\n") != strings.Join(wantLines, "\n") {
		t.Fatalf("plugin inventory changed; review and update %s\n got:\n%s", golden, strings.Join(got, "\n"))
	}
}

// BF-D6.5/D7.1: metadata is complete, unique and every kind is represented.
func TestPluginMetadataComplete(t *testing.T) {
	metas := wfcore.RegisteredMeta()
	if len(metas) == 0 {
		t.Fatal("no plugins registered")
	}
	kinds := map[wfcore.PluginKind]int{}
	seen := map[wfcore.PluginID]bool{}
	for _, m := range metas {
		if m.ID == "" || m.Version == "" || m.ABI == 0 {
			t.Fatalf("incomplete metadata: %+v", m)
		}
		if seen[m.ID] {
			t.Fatalf("duplicate plugin id %s", m.ID)
		}
		seen[m.ID] = true
		kinds[m.Kind]++
	}
	// Kinds whose issue is still open: interop (0702), control-interface (0004)
	// and telemetry-sink (0003). Every implemented capability kind must have a built-in.
	pending := map[wfcore.PluginKind]bool{
		wfcore.KindHook: true, wfcore.KindSandbox: true, wfcore.KindApprovalPolicy: true,
		wfcore.KindMcpClient: true, wfcore.KindTelemetrySink: true, wfcore.KindInterop: true,
		wfcore.KindControlInterface: true,
	}
	for _, k := range wfcore.AllPluginKinds() {
		if kinds[k] == 0 && !pending[k] {
			t.Errorf("no built-in plugin for kind %s", k)
		}
	}
}
