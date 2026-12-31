package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/tui/reducer"
)

const uiKindExport = "export_session"

// exportSession writes the current transcript as Markdown (issue 0870).
func (m *Model) exportSession(sid, raw string) {
	path := exportPath(raw, m.exportDir(sid))
	body := renderExportMarkdown(m.state.Sessions[sid], sid)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		m.setNotice("WF0870: export failed — " + err.Error())
		return
	}
	m.setNotice("Exported " + path)
}

func (m *Model) exportDir(sid string) string {
	if cwd := m.cwdOf(sid); cwd != "" {
		return cwd
	}
	if m.cfg.Cwd != "" {
		return m.cfg.Cwd
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func exportPath(raw, dir string) string {
	arg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "/export"))
	if arg == "" {
		return filepath.Join(dir, "wonderful-export.md")
	}
	if filepath.IsAbs(arg) {
		return arg
	}
	return filepath.Join(dir, arg)
}

func renderExportMarkdown(sm *reducer.SessionModel, sid string) string {
	var b strings.Builder
	b.WriteString("# Session " + sid + "\n")
	if sm == nil {
		return b.String()
	}
	for _, e := range sm.Entries {
		text := strings.TrimSpace(e.Text)
		if text == "" {
			continue
		}
		switch e.Kind {
		case reducer.EntryUser:
			b.WriteString("\n## User\n\n" + text + "\n")
		case reducer.EntryAssistantText:
			b.WriteString("\n## Assistant\n\n" + text + "\n")
		case reducer.EntryThinking:
			b.WriteString("\n## Thinking\n\n" + text + "\n")
		case reducer.EntryToolCall:
			title := e.Title
			if title == "" {
				title = text
			}
			b.WriteString("\n## Tool\n\n" + title + "\n")
		}
	}
	return b.String()
}
