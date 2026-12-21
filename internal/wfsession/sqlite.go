package wfsession

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// SQLitePluginID is the primary durable session backend.
const SQLitePluginID wfcore.PluginID = "session.sqlite"

// DefaultSQLitePath resolves $XDG_STATE_HOME/wonderful/session.db.
func DefaultSQLitePath() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "wonderful", "session.db")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "wonderful-session.db")
	}
	return filepath.Join(home, ".local", "state", "wonderful", "session.db")
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Session struct {
				SQLite struct {
					Path string `toml:"path"`
				} `toml:"sqlite"`
			} `toml:"session"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// SQLitePath returns the configured path: WF_SESSION_DB wins, then
// [plugins.options.session.sqlite] path, then the XDG default.
func SQLitePath() (string, error) {
	if p := os.Getenv("WF_SESSION_DB"); p != "" {
		return expandHome(p), nil
	}
	path := os.Getenv("WF_CONFIG")
	if path == "" {
		return DefaultSQLitePath(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return "", err
	}
	if p := raw.Plugins.Options.Session.SQLite.Path; p != "" {
		return expandHome(p), nil
	}
	return DefaultSQLitePath(), nil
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
	store *wfdurable.SQLiteStorage
	sess  *wfdurable.Session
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
	path, err := SQLitePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	store, err := wfdurable.OpenSQLite(path)
	if err != nil {
		return err
	}
	sess, err := wfdurable.Open(store)
	if err != nil {
		store.Close()
		return err
	}
	p.store, p.sess = store, sess
	wfcore.Provide[*wfdurable.Session](cx, sess)
	return nil
}

func (p *sqlitePlugin) Shutdown() {
	if p.sess != nil {
		p.sess.Close()
	}
}
