package wfsession

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// SQLitePluginID is the primary durable session backend.
const SQLitePluginID wfcore.PluginID = "session.sqlite"

// DefaultSessionDir resolves $XDG_STATE_HOME/wonderful/sessions.
func DefaultSessionDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "wonderful", "sessions")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "wonderful-sessions")
	}
	return filepath.Join(home, ".local", "state", "wonderful", "sessions")
}

// Settings is where sessions live and which one this process roots.
type Settings struct {
	Dir    string
	RootID string
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Session struct {
				SQLite struct {
					Dir       string `toml:"dir"`
					Path      string `toml:"path"`
					SessionID string `toml:"session_id"`
				} `toml:"sqlite"`
			} `toml:"session"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// LoadSettings resolves WF_SESSION_DIR/WF_SESSION_ID, then config, then the XDG
// default. A legacy single-file `path` or WF_SESSION_DB keeps working: its
// directory becomes the session dir and its base name the root session id.
func LoadSettings() (Settings, error) {
	return LoadSettingsContext(context.Background())
}

// LoadSettingsContext resolves settings with per-session Scope overrides
// taking precedence over process environment variables (issue 0806).
func LoadSettingsContext(ctx context.Context) (Settings, error) {
	if p := os.Getenv("WF_SESSION_DB"); p != "" {
		return fromPath(expandHome(p)), nil
	}
	dir := wfcore.ScopeString(ctx, wfcore.ScopeSessionDir, "WF_SESSION_DIR")
	root := wfcore.ScopeString(ctx, wfcore.ScopeSessionID, "WF_SESSION_ID")

	path := wfcore.ScopeString(ctx, wfcore.ScopeConfigPath, "WF_CONFIG")
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return Settings{}, err
		}
		var raw rawConfig
		if err := toml.Unmarshal(b, &raw); err != nil {
			return Settings{}, err
		}
		cfg := raw.Plugins.Options.Session.SQLite
		if cfg.Path != "" {
			return fromPath(expandHome(cfg.Path)), nil
		}
		if dir == "" {
			dir = expandHome(cfg.Dir)
		}
		if root == "" {
			root = cfg.SessionID
		}
	}
	if dir == "" {
		dir = DefaultSessionDir()
	}
	if root == "" {
		root = "root"
	}
	return Settings{Dir: dir, RootID: root}, nil
}

func fromPath(path string) Settings {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if base == "" {
		base = "root"
	}
	return Settings{Dir: filepath.Dir(path), RootID: base}
}

func expandHome(p string) string {
	if len(p) > 0 && p[0] == '~' {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

type sqlitePlugin struct {
	mgr  *wfdurable.Manager
	root *wfdurable.Session
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&sqlitePlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &sqlitePlugin{} },
	})
}

func (p *sqlitePlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: SQLitePluginID, Version: "0.0.0", Kind: wfcore.KindSessionStore,
		ABI: wfcore.PluginABI,
	}
}

func (p *sqlitePlugin) Init(cx *wfcore.PluginCtx) error {
	settings, err := LoadSettingsContext(cx.Context())
	if err != nil {
		return err
	}
	mgr, err := wfdurable.OpenManager(settings.Dir)
	if err != nil {
		return err
	}
	root, err := mgr.Open(settings.RootID)
	if err != nil {
		mgr.Close()
		return err
	}
	p.mgr, p.root = mgr, root
	wfcore.Provide[*wfdurable.Manager](cx, mgr)
	wfcore.Provide[*wfdurable.Session](cx, root)
	return nil
}

func (p *sqlitePlugin) Shutdown() {
	if p.mgr != nil {
		p.mgr.Close()
	}
}
