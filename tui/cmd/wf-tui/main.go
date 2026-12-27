// wf-tui is the standalone TUI client module entry point (issue 0805).
// It consumes only the wf.server.v1 wire protocol, never engine internals.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/view"
)

type model struct {
	size  view.Size
	theme theme.Theme
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.size = view.Size{Width: v.Width, Height: v.Height}
	case tea.KeyPressMsg:
		if v.String() == "q" || v.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m model) View() tea.View {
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
	th := theme.Detect(os.Getenv, theme.DetectLevel(os.Getenv))
	if _, err := tea.NewProgram(model{size: view.Size{Width: 80, Height: 24}, theme: th}).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
