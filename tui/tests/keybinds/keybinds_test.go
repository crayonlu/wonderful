package keybinds_test

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/keybinds"
)

func loadToml(t *testing.T, body string) (*keybinds.Bindings, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "keybindings.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return keybinds.Load(p)
}

func TestKeybindingsParseMatchAndGating(t *testing.T) {
	b, err := loadToml(t, `
[agent_screen]
model_picker = ["F6", "Alt+K"]
copy_last_reply = []
open_help = "Ctrl+H"
[scrollback_focused]
goto_bottom = "Shift+G"
goto_top = "g"
`)
	if err != nil {
		t.Fatal(err)
	}
	if !b.ReplacesDefault(keybinds.TableAgentScreen, "model_picker") ||
		!b.Unbound(keybinds.TableAgentScreen, "copy_last_reply") {
		t.Fatal("replaces/unbound flags wrong")
	}
	if act, ok := b.Match(keybinds.TableAgentScreen, tea.KeyPressMsg{Code: tea.KeyF6}, false); !ok || act != "model_picker" {
		t.Fatalf("F6 match = %q %v", act, ok)
	}
	if act, ok := b.Match(keybinds.TableAgentScreen, tea.KeyPressMsg{Code: 'k', Text: "k", Mod: tea.ModAlt}, false); !ok || act != "model_picker" {
		t.Fatalf("Alt+K match = %q %v", act, ok)
	}
	// Bare letter in scrollback requires vim nav mode.
	gKey := tea.KeyPressMsg{Code: 'g', Text: "g"}
	if _, ok := b.Match(keybinds.TableScrollbackFocused, gKey, false); ok {
		t.Fatal("bare g matched in non-vim scrollback")
	}
	if act, ok := b.Match(keybinds.TableScrollbackFocused, gKey, true); !ok || act != "goto_top" {
		t.Fatalf("vim g match = %q %v", act, ok)
	}
}

func TestKeybindingsRejectInvalidAndDuplicates(t *testing.T) {
	cases := []string{
		"[unknown_table]\nx = \"F6\"\n",
		"[agent_screen]\nnot_an_action = \"F6\"\n",
		"[agent_screen]\nmodel_picker = \"k\"\n",                              // bare letter hijacks prompt typing
		"[agent_screen]\nmodel_picker = \"F6\"\ncopy_last_reply = [\"F6\"]\n", // duplicate within table
		"[agent_screen]\nmodel_picker = \"BogusKey\"\n",
	}
	for _, body := range cases {
		if _, err := loadToml(t, body); err == nil {
			t.Fatalf("accepted invalid keybindings:\n%s", body)
		}
	}
	// Same chord in different context tables is allowed.
	if _, err := loadToml(t, "[always]\nopen_dashboard = \"F6\"\n[agent_screen]\nmodel_picker = \"F6\"\n"); err != nil {
		t.Fatalf("cross-table chord rejected: %v", err)
	}
}
