package app

import (
	"encoding/json"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/sahilm/fuzzy"
)

const (
	pickerKindModel  = "model"
	pickerKindEffort = "effort"
)

// pickerItem is one selectable option in a model or effort picker (0841).
type pickerItem struct {
	ID          string
	Label       string
	Description string
}

// pickerModal is the shared centered rounded-border picker for /model and /effort.
type pickerModal struct {
	Kind      string // "model" | "effort"
	Title     string
	Current   string
	Filter    string
	Items     []pickerItem
	Selected  int
	SessionID string
}

var effortPickerItems = []pickerItem{
	{ID: "low", Label: "low", Description: "fastest · minimal reasoning"},
	{ID: "medium", Label: "medium", Description: "balanced · default"},
	{ID: "high", Label: "high", Description: "deeper reasoning"},
	{ID: "max", Label: "max", Description: "maximum reasoning"},
}

// filtered narrows Items with case-insensitive fuzzy matching on ID and Label.
func (p *pickerModal) filtered() []pickerItem {
	if p == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(p.Filter))
	if q == "" {
		return append([]pickerItem(nil), p.Items...)
	}
	keys := make([]string, len(p.Items))
	for i, it := range p.Items {
		keys[i] = strings.ToLower(it.ID)
		if it.Label != "" && it.Label != it.ID {
			keys[i] += " " + strings.ToLower(it.Label)
		}
	}
	matches := fuzzy.Find(q, keys)
	out := make([]pickerItem, 0, len(matches))
	for _, m := range matches {
		out = append(out, p.Items[m.Index])
	}
	return out
}

// openModelPicker asks the server for the model catalogue without sending an
// empty model.set, and displays the fuzzy picker when the result arrives.
func (m *Model) openModelPicker(sid string) tea.Cmd {
	current := ""
	if row, ok := m.state.Roster[sid]; ok {
		current = row.ModelID
	}
	m.picker = &pickerModal{
		Kind: pickerKindModel, Title: "Choose model",
		Current: current, SessionID: sid,
	}
	m.closePalette()
	return m.opCall(sid, "model.list", nil)
}

// openEffortPicker shows the closed four-level reasoning effort picker.
func (m *Model) openEffortPicker(sid string) tea.Cmd {
	m.picker = &pickerModal{
		Kind: pickerKindEffort, Title: "Choose reasoning effort",
		Current: m.effort, SessionID: sid,
		Items: append([]pickerItem(nil), effortPickerItems...),
	}
	m.closePalette()
	return nil
}

// pickerCommand handles bare /model and /effort (no argument), returning true
// when the input was consumed by a picker. Explicit arguments fall through to
// the normal op route.
func (m *Model) pickerCommand(sid, text string) (tea.Cmd, bool) {
	fields := strings.Fields(text)
	if len(fields) != 1 || !strings.HasPrefix(fields[0], "/") {
		return nil, false
	}
	name := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	switch name {
	case "model", "m":
		return m.openModelPicker(sid), true
	case "effort":
		return m.openEffortPicker(sid), true
	}
	return nil, false
}

func pickerFirstText(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// parseModelList accepts []string, [{id,name,description}], and wrappers such
// as {models:[...]} or {items:[...]} returned by model.list.
func parseModelList(raw json.RawMessage) []pickerItem {
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		var out []pickerItem
		for _, el := range arr {
			if item, ok := parseModelItem(el); ok {
				out = append(out, item)
			}
		}
		return out
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	for _, key := range []string{"models", "items", "result", "list", "entries"} {
		if nested, ok := doc[key]; ok {
			if items := parseModelList(nested); len(items) > 0 {
				return items
			}
		}
	}
	return nil
}

func parseModelItem(raw json.RawMessage) (pickerItem, bool) {
	var id string
	if json.Unmarshal(raw, &id) == nil && id != "" {
		return pickerItem{ID: id, Label: id}, true
	}
	var obj struct {
		ID          string `json:"id"`
		Model       string `json:"model"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Provider    string `json:"provider"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return pickerItem{}, false
	}
	id = pickerFirstText(obj.ID, obj.Model, obj.Name)
	if id == "" {
		return pickerItem{}, false
	}
	label := pickerFirstText(obj.Name, obj.ID, obj.Model)
	desc := pickerFirstText(obj.Description, obj.Provider)
	return pickerItem{ID: id, Label: label, Description: desc}, true
}

func (m *Model) handlePickerKey(k tea.KeyPressMsg) tea.Cmd {
	p := m.picker
	if p == nil {
		return nil
	}
	s := k.String()
	if s == "esc" {
		m.picker = nil // Esc cancels with zero RPC calls
		return nil
	}
	items := p.filtered()
	n := len(items)
	switch s {
	case "up":
		if n > 0 {
			p.Selected = (p.Selected - 1 + n) % n
		}
		return nil
	case "down":
		if n > 0 {
			p.Selected = (p.Selected + 1) % n
		}
		return nil
	case "enter":
		if p.Selected < 0 || p.Selected >= n {
			return nil
		}
		return m.pickerSubmit(p, items[p.Selected])
	case "backspace":
		runes := []rune(p.Filter)
		if len(runes) > 0 {
			p.Filter = string(runes[:len(runes)-1])
		}
		p.Selected = 0
		return nil
	}
	if text := printable(k); text != "" {
		p.Filter += text
		p.Selected = 0
	}
	return nil
}

func (m *Model) pickerSubmit(p *pickerModal, item pickerItem) tea.Cmd {
	sid := p.SessionID
	op, key := "model.set", "model"
	if p.Kind == pickerKindEffort {
		op, key = "effort.set", "effort"
	}
	m.picker = nil
	args, err := json.Marshal(map[string]string{key: item.ID})
	if err != nil {
		return nil
	}
	return m.opCall(sid, op, args)
}

func renderPickerBody(p *pickerModal, width, height int, th theme.Theme) []string {
	inner := maxInt(minInt(width-8, modalMaxWidth-2), 16)
	out := []string{
		paint(th, "accent", true, p.Title),
		paint(th, "accent", false, "Filter: "+p.Filter+"▏"),
		paint(th, "muted", false, strings.Repeat("─", minInt(inner, 40))),
	}
	items := p.filtered()
	maxRows := maxInt(height-7, 1)
	sel := clampInt(p.Selected, 0, maxInt(len(items)-1, 0))
	start := 0
	if sel >= maxRows {
		start = sel - maxRows + 1
	}
	for i := start; i < len(items) && i < start+maxRows; i++ {
		it := items[i]
		selected := i == sel
		mark := "  "
		if selected {
			mark = paint(th, "accent", true, "▌ ")
		}
		current := "  "
		if it.ID == p.Current {
			current = paint(th, "success", false, "● ")
		}
		label := it.Label
		if label == "" {
			label = it.ID
		}
		if selected {
			label = paint(th, "accent", true, label)
		}
		line := mark + current + label
		if it.Description != "" {
			line += " " + paint(th, "muted", false, it.Description)
		}
		out = append(out, textutil.Truncate(line, inner))
	}
	if len(items) == 0 {
		out = append(out, paint(th, "muted", false, "  (no matching items)"))
	}
	return appendModalFooter(out, "↑/↓ select · type to filter · Enter apply · Esc cancel", inner, th)
}
