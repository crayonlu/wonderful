package wfconfig_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// AC-5: preset expansion is a reviewed golden; resolution failures are the
// expected WF1005 for plugins not built in this binary.
func TestPresetGolden(t *testing.T) {
	names := wfcore.PresetNames()
	var lines []string
	for _, name := range names {
		ids, ok := wfcore.PresetPlugins(name)
		if !ok {
			t.Fatalf("preset %s missing", name)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		strs := make([]string, len(ids))
		for i, id := range ids {
			strs[i] = string(id)
		}
		lines = append(lines, name+"|"+strings.Join(strs, ","))
	}
	got := strings.Join(lines, "\n") + "\n"
	path := filepath.Join("..", "..", "tests", "testdata", "presets.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v (UPDATE_GOLDEN=1)", err)
	}
	if strings.TrimSpace(string(want)) != strings.TrimSpace(got) {
		t.Fatalf("preset sets changed:\n%s", got)
	}
	for _, name := range names {
		_, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: name})
		if err == nil {
			continue
		}
		if wfcore.CodeOf(err) != wfcore.WF1005 {
			t.Fatalf("preset %s resolved with %v, want nil or WF1005", name, err)
		}
	}
	// Config validation owns WF1012; graph resolution reports WF1001.
	if _, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "nope"}); wfcore.CodeOf(err) != wfcore.WF1001 {
		t.Fatalf("unknown preset graph = %v, want WF1001", err)
	}
}
