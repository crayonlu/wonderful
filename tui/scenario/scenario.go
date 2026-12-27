// Package scenario parses YAML-driven C/S + PTY test scenarios (issue 0831).
package scenario

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Terminal is the PTY size.
type Terminal struct {
	Cols int `yaml:"cols"`
	Rows int `yaml:"rows"`
}

// Step is one scenario action.
type Step struct {
	SendKeys             string `yaml:"send_keys,omitempty"`
	WaitForText          string `yaml:"wait_for_text,omitempty"`
	AssertScreenContains string `yaml:"assert_screen_contains,omitempty"`
	KillServer           bool   `yaml:"kill_server,omitempty"`
	RestartServer        bool   `yaml:"restart_server,omitempty"`
}

// Scenario is one scripted PTY scenario.
type Scenario struct {
	Name               string            `yaml:"name"`
	Terminal           Terminal          `yaml:"terminal"`
	Env                map[string]string `yaml:"env,omitempty"`
	FakeProviderScript []string          `yaml:"fake_provider_script,omitempty"`
	Steps              []Step            `yaml:"steps"`
}

// Parse validates and decodes one scenario document.
func Parse(b []byte) (Scenario, error) {
	var s Scenario
	if err := yaml.Unmarshal(b, &s); err != nil {
		return Scenario{}, fmt.Errorf("scenario: %w", err)
	}
	if s.Name == "" {
		return Scenario{}, errors.New("scenario: name is required")
	}
	if len(s.Steps) == 0 {
		return Scenario{}, errors.New("scenario: at least one step is required")
	}
	if s.Terminal.Cols <= 0 {
		s.Terminal.Cols = 80
	}
	if s.Terminal.Rows <= 0 {
		s.Terminal.Rows = 24
	}
	return s, nil
}

// Load reads and parses a scenario file.
func Load(path string) (Scenario, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Scenario{}, err
	}
	return Parse(b)
}
