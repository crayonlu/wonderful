package wfredact

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// SaveVault persists only placeholder origins (for example "env:NAME"); the
// secret values stay in the environment and are never written.
func (r *Redactor) SaveVault(path string) error {
	if path == "" {
		return nil
	}
	r.mu.Lock()
	data, err := json.Marshal(r.origins)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadVault merges persisted origins so Restore works across processes.
func (r *Redactor) LoadVault(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var origins map[string]string
	if err := json.Unmarshal(b, &origins); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for p, origin := range origins {
		r.origins[p] = origin
	}
	return nil
}
