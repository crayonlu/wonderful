package app

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// uiKindCopyLast is the local UI action for /copy (0842).
const uiKindCopyLast = "copy_last"

// defaultCopyFunc writes to the platform clipboard utility. It returns a clear
// error when no system clipboard tool is installed rather than panicking.
func defaultCopyFunc(text string) error {
	var candidates [][]string
	if runtime.GOOS == "darwin" {
		candidates = [][]string{{"pbcopy"}}
	} else {
		candidates = [][]string{
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err != nil {
			return err
		}
		return nil
	}
	return errors.New("WF0842: no clipboard utility available (install pbcopy, wl-copy, xclip or xsel)")
}

// copyLastAssistant copies the newest non-empty assistant reply byte-for-byte
// using the injected CopyFunc (or the platform default). It never sends a prompt.
func (m *Model) copyLastAssistant(sid string) tea.Cmd {
	sm := m.state.Sessions[sid]
	text := ""
	if sm != nil {
		for i := len(sm.Entries) - 1; i >= 0; i-- {
			if sm.Entries[i].Kind == reducer.EntryAssistantText && sm.Entries[i].Text != "" {
				text = sm.Entries[i].Text
				break
			}
		}
	}
	if text == "" {
		m.setNotice("No assistant reply to copy")
		return nil
	}
	fn := m.cfg.CopyFunc
	if fn == nil {
		fn = defaultCopyFunc
	}
	if err := fn(text); err != nil {
		m.setNotice("WF0842: clipboard unavailable — " + err.Error())
		return nil
	}
	m.setNotice(fmt.Sprintf("Copied %d chars to clipboard", len([]rune(text))))
	return nil
}
