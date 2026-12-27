package wfcredentials

import (
	"context"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// Settings is the resolved credential-store configuration (0505).
type Settings struct {
	Path string
	// Strict makes a loose file mode a hard error at startup: the store is
	// repaired to 0600 and Open returns WF6301 so the operator cannot miss it.
	// A read repairs silently and reports through LastWarning.
	Strict bool
	// EnvFallback enables the WF_CREDENTIAL_<REF> lookup when the file has no
	// entry. Values are read on resolve and never written back.
	EnvFallback bool
}

// DefaultPath resolves <WF_HOME>/credentials/credentials.toml.
func DefaultPath() string {
	base := os.Getenv("WF_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return filepath.Join(os.TempDir(), "wf-credentials", "credentials.toml")
		}
		base = filepath.Join(home, ".wf")
	}
	return filepath.Join(base, "credentials", "credentials.toml")
}

type rawSettings struct {
	Plugins struct {
		Options map[string]map[string]any `toml:"options"`
	} `toml:"plugins"`
}

// LoadSettings resolves env, then `[plugins.options."credentials.file"]`, then
// the default path. The section name is quoted because the plugin id contains a
// dot, which TOML would otherwise read as a nested table.
func LoadSettings() (Settings, error) {
	return LoadSettingsContext(context.Background())
}

// LoadSettingsContext resolves credential settings honouring Scope config.
func LoadSettingsContext(ctx context.Context) (Settings, error) {
	s := Settings{Path: os.Getenv("WF_CREDENTIALS_PATH"), EnvFallback: true}
	if v, ok := os.LookupEnv("WF_CREDENTIALS_ENV_FALLBACK"); ok {
		s.EnvFallback = v != "0" && v != "false"
	}
	if v, ok := os.LookupEnv("WF_CREDENTIALS_STRICT"); ok {
		s.Strict = v == "1" || v == "true"
	}
	if path := wfcore.ScopeString(ctx, wfcore.ScopeConfigPath, "WF_CONFIG"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return Settings{}, err
		}
		var raw rawSettings
		if err := toml.Unmarshal(b, &raw); err != nil {
			return Settings{}, err
		}
		opts := raw.Plugins.Options["credentials.file"]
		if s.Path == "" {
			if p, ok := opts["path"].(string); ok {
				s.Path = expandHome(p)
			}
		}
		if v, ok := opts["strict_mode"].(bool); ok && os.Getenv("WF_CREDENTIALS_STRICT") == "" {
			s.Strict = v
		}
		if v, ok := opts["env_fallback"].(bool); ok && os.Getenv("WF_CREDENTIALS_ENV_FALLBACK") == "" {
			s.EnvFallback = v
		}
	}
	if s.Path == "" {
		s.Path = DefaultPath()
	}
	return s, nil
}

func expandHome(p string) string {
	if len(p) > 1 && p[0] == '~' && (p[1] == '/' || p[1] == filepath.Separator) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
