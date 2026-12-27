// wf-tui is the standalone TUI client module entry point (issue 0805, 0831).
// It consumes only the wf.server.v1 wire protocol, never engine internals.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/view"
)

// standaloneModel is the no-server, static welcome view (0805).
type standaloneModel struct {
	size  view.Size
	theme theme.Theme
}

func (m standaloneModel) Init() tea.Cmd { return nil }

func (m standaloneModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		w, h := v.Width, v.Height
		if w < 1 {
			w = 1
		}
		if h < 1 {
			h = 1
		}
		m.size = view.Size{Width: w, Height: h}
	case tea.KeyPressMsg:
		if v.String() == "q" || v.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m standaloneModel) View() tea.View {
	v := tea.NewView(view.Render(view.ViewState{
		Title:      "wonderful TUI",
		Lines:      []string{"Connecting to wf.server.v1...", "Press q to quit."},
		StatusLine: "READY",
		Mode:       "simple",
	}, m.size, m.theme))
	v.AltScreen = true
	return v
}

func main() {
	socket := flag.String("socket", "", "wf-server Unix socket path")
	token := flag.String("token", "", "wf-server auth token")
	serverBin := flag.String("server-bin", "", "wf-server binary to spawn on demand")
	startNew := flag.Bool("new", false, "start a new session immediately")
	resume := flag.String("resume", "", "resume an existing session by id")
	cwd := flag.String("cwd", "", "working directory for new sessions")
	flag.Parse()
	initialPrompt := strings.Join(flag.Args(), " ")

	envSocket := os.Getenv("WF_SERVER_SOCKET")
	envBin := os.Getenv("WF_SERVER_BIN")
	sock := *socket
	if sock == "" {
		sock = envSocket
	}
	bin := *serverBin
	if bin == "" {
		bin = envBin
	}
	// An explicitly empty WF_SERVER_SOCKET (or --socket=) opts out of
	// connect-or-spawn so hermetic PTY tests stay standalone.
	optOut := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "socket" && *socket == "" {
			optOut = true
		}
	})
	if _, ok := os.LookupEnv("WF_SERVER_SOCKET"); ok && envSocket == "" && *socket == "" {
		optOut = true
	}

	th := theme.Detect(os.Getenv, theme.DetectLevel(os.Getenv))
	size := view.Size{Width: 80, Height: 24}
	tok := *token
	connected := false
	if sock != "" || bin != "" || !optOut {
		connected = true
		// Connect or spawn eagerly so a fresh server is ready before the first
		// frame; app.New also wires ConnectOrSpawn for later reconnects.
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		s, t, err := app.ConnectOrSpawn(ctx, sock, bin)
		cancel()
		if err == nil {
			sock = s
			if *token == "" {
				tok = t
			}
		}
	}

	var model tea.Model
	if connected {
		cs := app.New(app.Config{
			SocketPath: sock, Token: tok, ServerBin: bin, Theme: th, Size: size,
			Cwd: *cwd, StartNew: *startNew, ResumeSession: *resume, InitialPrompt: initialPrompt,
		})
		defer cs.Close()
		model = cs
	} else {
		model = standaloneModel{size: size, theme: th}
	}
	if _, err := tea.NewProgram(model).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
