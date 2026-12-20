package wffs_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wffs"
	_ "github.com/crayonlu/wonderful/internal/wftool"
)

func TestToolFsRegistersIntoRegistry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WF_WORKSPACE", dir)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"tool.registry", wffs.PluginID}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	defer run.Shutdown()
	reg, ok := wfcore.Get[wfcore.ToolRegistry](run.Ctx("tool.registry"))
	if !ok {
		t.Fatal("registry not provided")
	}
	names := reg.KnownNames()
	sort.Strings(names)
	if strings.Join(names, ",") != "edit,read,write" {
		t.Fatalf("names = %v", names)
	}
}
