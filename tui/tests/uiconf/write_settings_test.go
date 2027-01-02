package uiconf_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/tui/config"
)

func TestUpdateSettingsFilePreservesOtherKeysAndAtomicMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tui.toml")
	initial := `
[ui]
theme = "dark"
compact_mode = false

[ui.status_line]
type = "command"
command = "echo hi"

[features]
keybindings = true
`
	if err := os.WriteFile(p, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	err := config.UpdateSettingsFile(p,
		map[string]any{"ui.compact_mode": true, "ui.scroll_speed": int64(75), "keys.vim": "nav"},
		[]string{"ui.theme"})
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v err=%v, want 0600", st, err)
	}
	b, _ := os.ReadFile(p)
	var doc map[string]any
	if err := toml.Unmarshal(b, &doc); err != nil {
		t.Fatalf("written file not valid TOML: %v\n%s", err, b)
	}
	ui := doc["ui"].(map[string]any)
	if ui["compact_mode"] != true || ui["theme"] != nil {
		t.Fatalf("ui table after update = %+v", ui)
	}
	sl := ui["status_line"].(map[string]any)
	if sl["command"] != "echo hi" {
		t.Fatalf("unrelated ui.status_line lost: %+v", sl)
	}
	keys := doc["keys"].(map[string]any)
	if keys["vim"] != "nav" {
		t.Fatalf("keys.vim not written: %+v", doc["keys"])
	}
	loaded, err := config.LoadMerged(p, "", func(string) string { return "" })
	if err != nil || loaded.KeysVim != "nav" || loaded.UI.ScrollSpeed != 75 || loaded.UI.Theme != "terminal" {
		t.Fatalf("LoadMerged after write = %+v err=%v", loaded, err)
	}

	// Malformed existing file is refused and left untouched.
	badPath := filepath.Join(t.TempDir(), "broken.toml")
	if err := os.WriteFile(badPath, []byte("[ui\nbroken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.UpdateSettingsFile(badPath, map[string]any{"ui.theme": "dark"}, nil); err == nil ||
		!strings.Contains(err.Error(), "WF0828") {
		t.Fatalf("malformed file overwrite error = %v", err)
	}
	if after, _ := os.ReadFile(badPath); string(after) != "[ui\nbroken" {
		t.Fatal("malformed file content was modified")
	}
	// Missing parent dir is created.
	nested := filepath.Join(t.TempDir(), "sub", "dir", "tui.toml")
	if err := config.UpdateSettingsFile(nested, map[string]any{"ui.theme": "light"}, nil); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("nested write failed: %v", err)
		}
	}
}
