package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// UpdateSettingsFile applies dotted-key updates (e.g. "ui.theme", "keys.vim")
// and removals to the TUI TOML file at path while preserving unrelated tables
// and keys. Writes atomically with 0600 permissions. Malformed existing files
// are never overwritten (returns WF0828).
func UpdateSettingsFile(path string, set map[string]any, remove []string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("WF0828: cannot save settings: empty tui config path")
	}
	doc := map[string]any{}
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("WF0828: read tui config %s: %w", path, err)
		}
	} else if len(strings.TrimSpace(string(b))) > 0 {
		if err := toml.Unmarshal(b, &doc); err != nil {
			return fmt.Errorf("WF0828: refusing to overwrite malformed tui config %s: %w", path, err)
		}
	}

	applyOne := func(key string, val any, del bool) error {
		tableName, field, ok := strings.Cut(key, ".")
		if !ok || tableName == "" || field == "" || strings.Contains(field, ".") {
			return fmt.Errorf("WF0828: unsupported setting key %q", key)
		}
		tbl, ok := doc[tableName].(map[string]any)
		if !ok {
			if del {
				return nil
			}
			tbl = map[string]any{}
			doc[tableName] = tbl
		}
		if del {
			delete(tbl, field)
		} else {
			tbl[field] = val
		}
		return nil
	}
	for k, v := range set {
		if err := applyOne(k, v, false); err != nil {
			return err
		}
	}
	for _, k := range remove {
		if err := applyOne(k, nil, true); err != nil {
			return err
		}
	}

	out, err := toml.Marshal(doc)
	if err != nil {
		return fmt.Errorf("WF0828: encode tui settings: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("WF0828: create config dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tui-settings-*.toml")
	if err != nil {
		return fmt.Errorf("WF0828: create temp config: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("WF0828: write temp config: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("WF0828: chmod temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("WF0828: close temp config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("WF0828: replace tui config: %w", err)
	}
	return nil
}
