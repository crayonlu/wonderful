package wfrewind

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// SideEffectKind classifies a side effect that a rewind cannot undo.
type SideEffectKind string

const (
	SideShellRemote SideEffectKind = "shell_remote"
	SideBackground  SideEffectKind = "background_task"
	SideSubagent    SideEffectKind = "subagent"
	SideMcpWrite    SideEffectKind = "mcp_write"
	disclosureLine                 = "side effect not reverted"
)

// Disclosure is one structured side-effect report.
type Disclosure struct {
	Kind   SideEffectKind `json:"kind"`
	Detail string         `json:"detail"`
	Line   string         `json:"line"`
}

// ScanDisclosures inspects the abandoned range for irreversible effects.
func ScanDisclosures(entries []wfdurable.Entry, after uint64) ([]Disclosure, error) {
	seen := map[string]bool{}
	var out []Disclosure
	for _, e := range entries {
		if uint64(e.ID) <= after {
			continue
		}
		for _, m := range e.Model {
			call, ok := m.(message.ItemToolCall)
			if !ok {
				continue
			}
			kind, detail, hit := classify(call)
			if !hit {
				continue
			}
			key := string(kind) + "\x00" + detail
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Disclosure{Kind: kind, Detail: detail, Line: disclosureLine})
		}
	}
	return out, nil
}

// classify maps one tool call to a side effect.
func classify(call message.ItemToolCall) (SideEffectKind, string, bool) {
	switch {
	case call.Name == "shell":
		var args struct {
			Command         string `json:"command"`
			RunInBackground bool   `json:"run_in_background"`
		}
		_ = jsonUnmarshal(call.Arguments, &args)
		if args.RunInBackground {
			return SideBackground, args.Command, true
		}
		cmd := strings.ToLower(args.Command)
		if strings.Contains(cmd, "ssh ") || strings.Contains(cmd, "git push") || strings.Contains(cmd, "scp ") {
			return SideShellRemote, args.Command, true
		}
		return "", "", false
	case call.Name == "spawn_task" || call.Name == "send_task" || call.Name == "stop_task":
		return SideSubagent, call.Name, true
	case strings.HasPrefix(call.Name, "mcp_"):
		return SideMcpWrite, call.Name, true
	}
	return "", "", false
}

// disclosuresFor scans the range abandoned by a rewind to target.
func (s *Store) disclosuresFor(target uint64) ([]Disclosure, error) {
	if !s.cfg.DiscloseIrreversible {
		return nil, nil
	}
	if s.sess == nil {
		return nil, &wfcore.WFError{Code: wfcore.WF7204, Op: "disclosure_unscanned",
			Msg:  "cannot scan for side effects without the session log",
			Hint: "attach the session before rewinding"}
	}
	return ScanDisclosures(s.sess.Entries(s.conv), target)
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// Config is the rewind.shadowgit configuration.
type Config struct {
	ShadowDir            string `toml:"shadow_dir"`
	DiscloseIrreversible bool   `toml:"disclose_irreversible"`
	AutoCheckpoint       string `toml:"auto_checkpoint"`
	MaxSnapshotBytes     int64  `toml:"max_snapshot_bytes"`
	// Session scopes checkpoints. Two conversations in one workspace share the
	// shadow repository but must never share checkpoint ids.
	Session string `toml:"session"`
}

// DefaultConfig returns the issue defaults.
func DefaultConfig() Config {
	return Config{
		ShadowDir:            defaultShadowDir(),
		DiscloseIrreversible: true,
		AutoCheckpoint:       "user_turn",
		MaxSnapshotBytes:     256 << 20,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.ShadowDir == "" {
		c.ShadowDir = d.ShadowDir
	}
	if c.AutoCheckpoint == "" {
		c.AutoCheckpoint = d.AutoCheckpoint
	}
	if c.MaxSnapshotBytes <= 0 {
		c.MaxSnapshotBytes = d.MaxSnapshotBytes
	}
	return c
}

func defaultShadowDir() string {
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return filepath.Join(v, "wonderful", "shadow")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "wonderful-shadow")
	}
	return filepath.Join(home, ".local", "share", "wonderful", "shadow")
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Rewind Config `toml:"rewind"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// LoadConfig reads [plugins.options.rewind].
func LoadConfig(path string) (Config, error) {
	if path == "" {
		return DefaultConfig(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return raw.Plugins.Options.Rewind.withDefaults(), nil
}
