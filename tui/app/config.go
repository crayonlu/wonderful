package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/theme"
)

func loadUIConfig(get func(string) string) (config.File, error) {
	path := get("WF_TUI_CONFIG")
	if path == "" {
		if home, err := os.UserHomeDir(); err == nil {
			p := filepath.Join(home, ".wonderful", "tui.toml")
			if _, err := os.Stat(p); err == nil {
				path = p
			}
		}
	}
	if path == "" {
		return config.Default(), nil
	}
	return config.Load(path)
}

// detectThemeName resolves the display label for auto/WF_THEME selection.
func detectThemeName(th theme.Theme, get func(string) string) string {
	if name := strings.ToLower(strings.TrimSpace(get("WF_THEME"))); name != "" {
		if _, ok := theme.ByName(name); ok {
			return name
		}
	}
	switch th.Name {
	case "light":
		return "wonderful-day"
	case "terminal":
		return "terminal"
	case "mono":
		return "mono"
	default:
		return "wonderful-night"
	}
}

func resolveSocket(sock string) string {
	if sock != "" {
		return sock
	}
	return os.Getenv("WF_SERVER_SOCKET")
}

func readTokenFile(sock string) string {
	if tok := os.Getenv("WF_SERVER_TOKEN"); tok != "" {
		return tok
	}
	if sock == "" {
		sock = os.Getenv("WF_SERVER_SOCKET")
	}
	if sock == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(sock), "auth-token"))
	if err != nil {
		return ""
	}
	tok := strings.TrimSpace(string(b))
	if len(tok) > 512 {
		tok = tok[:512]
	}
	return tok
}

// callCtx bounds every protocol call so a stalled server never hangs the UI.
func callCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}
