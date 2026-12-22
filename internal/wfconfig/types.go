// Package wfconfig implements core.config (issue 0002): four ordered TOML
// layers (env < user < project < managed), managed pins, strict validation and
// secret-redacted dumps.
package wfconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Layer is one configuration source, lowest priority first.
type Layer string

const (
	LayerEnv     Layer = "env"
	LayerUser    Layer = "user"
	LayerProject Layer = "project"
	LayerManaged Layer = "managed"
)

// Provenance records where one leaf value came from.
type Provenance struct {
	Source       Layer  `json:"source"`
	Path         string `json:"path,omitempty"`
	OverriddenBy Layer  `json:"overridden_by,omitempty"`
}

// Config is the merged, provenance-tracked configuration.
type Config struct {
	Table      map[string]any        `json:"table"`
	Provenance map[string]Provenance `json:"provenance"`
	Preset     string                `json:"preset,omitempty"`
	Pins       []string              `json:"pins,omitempty"`
	Sources    []string              `json:"sources,omitempty"`
}

// Options controls layer discovery.
type Options struct {
	Home         string
	Cwd          string
	Env          map[string]string
	TrustProject bool
	UserFile     string
	ProjectFile  string
	ManagedFiles []string
	SkipManaged  bool
}

// DefaultOptions resolves the conventional paths.
func DefaultOptions() Options {
	home, _ := os.UserHomeDir()
	base := os.Getenv("WF_HOME")
	if base == "" {
		base = filepath.Join(home, ".wonderful")
	}
	cwd, _ := os.Getwd()
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return Options{
		Home:         home,
		Cwd:          cwd,
		Env:          env,
		TrustProject: env["WF_TRUST_PROJECT"] == "1",
		UserFile:     filepath.Join(base, "config.toml"),
		ProjectFile:  filepath.Join(cwd, ".wf", "config.toml"),
		ManagedFiles: []string{"/etc/wf/managed.toml", filepath.Join(base, "managed.toml")},
	}
}

// Secret is a configuration string that never renders its value.
type Secret string

func (Secret) String() string   { return "<redacted>" }
func (Secret) GoString() string { return "<redacted>" }
func (s Secret) Expose() string { return string(s) }

// ConfigError is one validation failure. It never contains a source line.
type ConfigError struct {
	Code     string
	Path     string
	Expected string
	Hint     string
	Layer    Layer
}

// Unwrap exposes the typed code to wfcore.CodeOf.
func (e ConfigError) Unwrap() error {
	return &wfcore.WFError{Code: wfcore.WFCode(e.Code), Op: "config", Msg: e.Path}
}

func (e ConfigError) Error() string {
	msg := fmt.Sprintf("%s config key `%s`", e.Code, e.Path)
	if e.Expected != "" {
		msg += ": expected " + e.Expected
	}
	if e.Layer != "" {
		msg += " (layer " + string(e.Layer) + ")"
	}
	if e.Hint != "" {
		msg += "; " + e.Hint
	}
	return msg
}

func cfgErr(code, path, expected, hint string, layer Layer) ConfigError {
	return ConfigError{Code: code, Path: path, Expected: expected, Hint: hint, Layer: layer}
}
