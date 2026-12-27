// Package status renders the configurable TUI status line (issue 0828):
// ordered items, single line, overflow drops low-priority items first and never
// drops the connection badge.
package status

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/textutil"
)

// Item identifies one status-line segment.
type Item string

const (
	ItemModel       Item = "model"
	ItemContext     Item = "context"
	ItemCWD         Item = "cwd"
	ItemGit         Item = "git"
	ItemTurnTimer   Item = "turn-timer"
	ItemSessionName Item = "session-name"
	ItemConnection  Item = "connection"
)

// DefaultAlarmPercent is the context watermark that renders the context item
// as an alarm (amber in the styled wrapper).
const DefaultAlarmPercent = 80

// State is the data a status line renders.
type State struct {
	Model               string
	ContextPercent      int
	ContextAlarmPercent int
	CWD                 string
	GitBranch           string
	TurnElapsed         time.Duration
	SessionName         string
	ConnState           string // ready | reconnecting | closed
}

// ContextAlarm reports whether the context usage crossed the alarm watermark.
func ContextAlarm(st State) bool {
	threshold := st.ContextAlarmPercent
	if threshold <= 0 {
		threshold = DefaultAlarmPercent
	}
	return st.ContextPercent >= threshold
}

// dropPriority is lowest-priority first.
var dropPriority = []Item{ItemGit, ItemTurnTimer, ItemCWD, ItemSessionName, ItemModel, ItemContext}

func itemText(it Item, st State) string {
	switch it {
	case ItemModel:
		if st.Model == "" {
			return ""
		}
		return textutil.Truncate(st.Model, 30)
	case ItemContext:
		return fmt.Sprintf("%d%% ctx", st.ContextPercent)
	case ItemCWD:
		if st.CWD == "" {
			return ""
		}
		return textutil.Truncate(filepath.Base(st.CWD), 40)
	case ItemGit:
		if st.GitBranch == "" {
			return ""
		}
		return "git:" + st.GitBranch
	case ItemTurnTimer:
		if st.TurnElapsed < time.Second {
			return ""
		}
		d := st.TurnElapsed.Round(time.Second)
		return d.String()
	case ItemSessionName:
		if st.SessionName == "" {
			return ""
		}
		return textutil.Truncate(st.SessionName, 40)
	case ItemConnection:
		switch st.ConnState {
		case "", "ready":
			return ""
		case "reconnecting":
			return "[reconnecting…]"
		default:
			return "[offline]"
		}
	}
	return ""
}

// RenderStatusLine renders the configured items into exactly one line no wider
// than width. Overflow drops items in the documented low-priority order; the
// connection badge is never dropped.
func RenderStatusLine(items []Item, st State, width int) string {
	if width < 1 {
		width = 1
	}
	active := make(map[Item]bool, len(items))
	var order []Item
	for _, it := range items {
		if active[it] {
			continue
		}
		active[it] = true
		order = append(order, it)
	}
	// Connection badge always comes first and cannot be dropped.
	conn := itemText(ItemConnection, st)

	render := func() string {
		var parts []string
		if conn != "" {
			parts = append(parts, conn)
		}
		for _, it := range order {
			if !active[it] || it == ItemConnection {
				continue
			}
			if txt := itemText(it, st); txt != "" {
				parts = append(parts, txt)
			}
		}
		return strings.Join(parts, " │ ")
	}

	out := render()
	if textutil.Width(out) <= width {
		return out
	}
	for _, it := range dropPriority {
		if !active[it] {
			continue
		}
		delete(active, it)
		out = render()
		if textutil.Width(out) <= width {
			return out
		}
	}
	// Nothing left to drop (only the connection badge remains): truncate it.
	return textutil.Truncate(out, width)
}
