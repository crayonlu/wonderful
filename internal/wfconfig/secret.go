package wfconfig

import (
	"bytes"
	"encoding/json"
	"strings"
)

var sensitive = []string{"key", "token", "secret", "password", "credential"}

func sensitiveKey(k string) bool {
	low := strings.ToLower(k)
	for _, s := range sensitive {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}

// Redacted returns a deep copy with sensitive leaf values masked.
func Redacted(t map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range t {
		switch x := v.(type) {
		case map[string]any:
			out[k] = Redacted(x)
		default:
			if sensitiveKey(k) {
				out[k] = "<redacted>"
				continue
			}
			out[k] = v
		}
	}
	return out
}

// Dump returns deterministic, redacted JSON with provenance.
func Dump(cfg *Config) ([]byte, error) {
	payload := struct {
		Table      map[string]any        `json:"table"`
		Provenance map[string]Provenance `json:"provenance"`
		Preset     string                `json:"preset,omitempty"`
		Pins       []string              `json:"pins,omitempty"`
		Sources    []string              `json:"sources,omitempty"`
	}{
		Table: Redacted(cfg.Table), Provenance: cfg.Provenance,
		Preset: cfg.Preset, Pins: cfg.Pins, Sources: cfg.Sources,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
