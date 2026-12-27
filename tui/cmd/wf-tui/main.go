// wf-tui is the standalone TUI client module entry point (issue 0805, 0831).
// It consumes only the wf.server.v1 wire protocol, never engine internals.
package main

import (
	"flag"
	"fmt"
	"os"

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
	socket := flag.String("socket", os.Getenv("WF_SERVER_SOCKET"), "wf-server Unix socket path")
	token := flag.String("token", os.Getenv("WF_SERVER_TOKEN"), "wf-server auth token")
	flag.Parse()

	th := theme.Detect(os.Getenv, theme.DetectLevel(os.Getenv))
	var model tea.Model
	if *socket != "" {
		cs := app.New(app.Config{
			SocketPath: *socket, Token: *token, Theme: th,
			Size: view.Size{Width: 80, Height: 24},
		})
		defer cs.Close()
		model = cs
	} else {
		model = standaloneModel{size: view.Size{Width: 80, Height: 24}, theme: th}
	}
	if _, err := tea.NewProgram(model).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
