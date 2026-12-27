package transcript

import (
	"strings"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// DetailModel is the pure input of the session detail view.
type DetailModel struct {
	Title      string
	Info       string // status line text (model, context, etc.)
	Transcript *reducer.SessionModel
	Draft      string
	Top        int
	FollowTail bool
	Cache      *RenderCache
}

// RenderDetail renders the whole detail screen as exactly height lines, each
// at most width visible columns: a header row, the transcript viewport, the
// prompt input row and the status row. It is a pure function of the model.
func RenderDetail(m DetailModel, width, height int, th theme.Theme) string {
	_ = th
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	if m.Cache == nil {
		m.Cache = NewRenderCache()
	}
	lines := make([]string, 0, height)
	lines = append(lines, textutil.Truncate(m.Title, width))

	bodyHeight := height - 3
	if bodyHeight < 0 {
		bodyHeight = 0
	}
	if bodyHeight > 0 {
		top := m.Top
		if m.FollowTail {
			total := EstimateTotalHeight(m.Transcript, width, m.Cache)
			if t := total - bodyHeight; t > 0 {
				top = t
			} else {
				top = 0
			}
		}
		res := RenderViewport(m.Transcript, width, bodyHeight, top, m.Cache)
		for i := 0; i < bodyHeight; i++ {
			if i < len(res.Lines) {
				lines = append(lines, res.Lines[i])
			} else {
				lines = append(lines, "")
			}
		}
	}
	lines = append(lines, textutil.Truncate("> "+m.Draft, width))
	lines = append(lines, textutil.Truncate(m.Info, width))

	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Pad(lines[i], width)
	}
	return strings.Join(lines, "\n")
}
