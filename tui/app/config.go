package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/config"
)

func resolveTUIConfigPath(get func(string) string) string {
	if p := get("WF_TUI_CONFIG"); p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".wonderful", "tui.toml")
	}
	return ""
}

func loadUIConfig(get func(string) string) (config.File, error) {
	tuiPath := resolveTUIConfigPath(get)
	mainPath := get("WF_CONFIG")
	if mainPath == "" {
		if home, err := os.UserHomeDir(); err == nil {
			mainPath = filepath.Join(home, ".wonderful", "config.toml")
		}
	}
	return config.LoadMerged(tuiPath, mainPath, get)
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
