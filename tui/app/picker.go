package app

import (
	"encoding/json"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/sahilm/fuzzy"
)

const (
	pickerKindModel  = "model"
	pickerKindEffort = "effort"
	pickerKindResume = "resume"
)

// pickerItem is one selectable option in a model, effort or resume picker.
type pickerItem struct {
	ID          string
	Label       string
	Description string
}

// pickerModal is the shared centered rounded-border picker for /model,
// /effort and /resume. When used inline as an argument combobox it renders
// above the composer instead of as a centered modal.
type pickerModal struct {
	Kind          string // "model" | "effort" | "resume"
	Title         string
	Current       string
	Filter        string
	Items         []pickerItem
	Selected      int
	SessionID     string
	Loading       bool
	SearchMode    bool   // Grok /resume: "/" enters text search; default focus is list
	DeleteArmedID string // Grok /resume: "d" arms delete, "y" confirms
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
		if it.Description != "" {
			keys[i] += " " + strings.ToLower(it.Description)
		}
	}
	matches := fuzzy.Find(q, keys)
	out := make([]pickerItem, 0, len(matches))
	for _, m := range matches {
		out = append(out, p.Items[m.Index])
	}
	return out
}

// An explicit model switch can select a custom ID absent from the last list.
func (m *Model) ensureCatalogModel(id string) {
	for _, item := range m.modelCatalog {
		if item.ID == id {
			return
		}
	}
	m.modelCatalog = append(m.modelCatalog, pickerItem{ID: id, Label: id})
	if p := m.modelChooser(); p != nil && p.SessionID == m.catalogSession && !p.Loading {
		p.Items = m.modelCatalog
	}
}

func (m *Model) modelChooser() *pickerModal {
	if m.picker != nil && m.picker.Kind == pickerKindModel {
		return m.picker
	}
	if m.paletteKind == paletteArg && m.argBox != nil && m.argBox.Kind == pickerKindModel {
		return m.argBox
	}
	return nil
}

// openModelPicker asks the server for the model catalogue without sending an
// empty model.set, and displays the fuzzy picker when the result arrives.
func (m *Model) openModelPicker(sid string) tea.Cmd {
	if sid == "" {
		m.setNotice("Open a session to choose a model")
		return nil
	}
	current := ""
	if row, ok := m.state.Roster[sid]; ok {
		current = row.ModelID
	}
	m.picker = &pickerModal{
		Kind: pickerKindModel, Title: "Choose model",
		Current: current, SessionID: sid, Loading: true,
	}
	m.closePalette()
	return m.opCall(sid, "model.list", nil)
}

// openEffortPicker shows the closed four-level reasoning effort picker.
func (m *Model) openEffortPicker(sid string) tea.Cmd {
	m.picker = &pickerModal{
		Kind: pickerKindEffort, Title: "Choose reasoning effort",
		Current: firstNonEmpty(m.effort, "medium"), SessionID: sid,
		Items: append([]pickerItem(nil), effortPickerItems...),
	}
	m.closePalette()
	return nil
}

// closedSetArgKind maps a slash command name (or alias) to its picker kind.
func closedSetArgKind(name string) (string, bool) {
	switch strings.ToLower(name) {
	case "model", "m":
		return pickerKindModel, true
	case "effort":
		return pickerKindEffort, true
	}
	return "", false
}

// newArgBox builds the inline argument combobox shown after "/model " or
// "/effort ". Its filter is the text typed after the space.
func (m *Model) newArgBox(kind, sid, filter string) *pickerModal {
	box := &pickerModal{Kind: kind, Filter: filter, SessionID: sid}
	switch kind {
	case pickerKindModel:
		box.Title = "Choose model"
		box.Loading = true
		if m.catalogSession == sid && len(m.modelCatalog) > 0 {
			box.Items = m.modelCatalog
			box.Loading = false
		}
		if row, ok := m.state.Roster[sid]; ok {
			box.Current = row.ModelID
		}
	case pickerKindEffort:
		box.Title = "Choose reasoning effort"
		box.Items = append([]pickerItem(nil), effortPickerItems...)
		box.Current = m.effort
	}
	return box
}

// pickerCommand handles bare /model, /effort and /resume, returning true when
// the input was consumed by a picker. Explicit model/effort arguments fall
// through to the normal op route.
func (m *Model) pickerCommand(sid, text string) (tea.Cmd, bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return nil, false
	}
	name := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	if name == "resume" {
		if len(fields) == 1 {
			return m.openResumePicker(), true
		}
		arg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), fields[0]))
		return m.loadResumeSession(arg), true
	}
	if len(fields) > 1 {
		return nil, false
	}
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
		seen := make(map[string]bool, len(arr))
		out := make([]pickerItem, 0, len(arr))
		for _, el := range arr {
			item, ok := parseModelItem(el)
			item.ID = strings.TrimSpace(item.ID)
			if !ok || item.ID == "" || seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			item.Label = strings.TrimSpace(item.Label)
			out = append(out, item)
		}
		return out
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	for _, key := range []string{"models", "items", "result", "list", "entries"} {
		if nested, ok := doc[key]; ok {
			if items := parseModelList(nested); items != nil {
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
	desc := strings.TrimSpace(obj.Description)
	provider := strings.TrimSpace(obj.Provider)
	if desc == "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(label)), strings.ToLower(provider)+"/") {
		desc = provider
	}
	return pickerItem{ID: id, Label: label, Description: desc}, true
}

func (m *Model) handlePickerKey(k tea.KeyPressMsg) tea.Cmd {
	p := m.picker
	if p == nil {
		return nil
	}
	if p.Kind == pickerKindResume {
		return m.handleResumePickerKey(p, k)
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
	case "down", "tab":
		if n > 0 {
			p.Selected = (p.Selected + 1) % n
		}
		return nil
	case "shift+tab":
		if n > 0 {
			p.Selected = (p.Selected - 1 + n) % n
		}
		return nil
	case "enter":
		if p.Loading {
			return nil
		}
		if n == 0 {
			// Combobox: no match and non-empty filter submits a custom value
			// (model ID or theme name). Empty filter keeps the modal open with
			// a hint instead of silently ignoring Enter (0846).
			if custom := strings.TrimSpace(p.Filter); custom != "" &&
				p.Kind != pickerKindEffort && p.Kind != pickerKindResume {
				return m.pickerSubmit(p, pickerItem{ID: custom, Label: custom})
			}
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
	if p.Kind == pickerKindResume {
		m.picker = nil
		return m.loadResumeSession(item.ID)
	}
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

// Return the item range with the body so click targets never depend on the
// rendered (possibly truncated or repeated) text of a label.
func renderPickerBody(p *pickerModal, width, room int, th theme.Theme) (body []string, first, count int) {
	inner := modalContentWidth(width)
	if room < 1 {
		room = 1
	}
	line1 := paint(th, "accent", false, "Filter: "+p.Filter+"▏")
	if p.Kind == pickerKindResume {
		switch {
		case p.DeleteArmedID != "":
			lbl := p.DeleteArmedID
			for _, it := range p.Items {
				if it.ID == p.DeleteArmedID {
					lbl = it.Label
					break
				}
			}
			line1 = paint(th, "danger", true, textutil.Truncate(`Press y to permanently delete "`+lbl+`" · Esc cancel`, inner))
		case p.SearchMode:
			line1 = paint(th, "accent", false, textutil.Truncate("search: "+p.Filter+"▏", inner))
		default:
			line1 = paint(th, "muted", false, "/ to search")
			if p.Filter != "" {
				line1 += paint(th, "muted", false, "  ("+p.Filter+")")
			}
		}
	}
	out := []string{
		paint(th, "accent", true, p.Title),
		line1,
	}
	if room >= 8 && len(out) <= room-5 {
		out = append(out, paint(th, "border", false, strings.Repeat("─", inner)), "")
	}
	if p.Loading {
		if len(out) < room {
			return append(out, paint(th, "muted", false, "Loading models…")), 0, 0
		}
		return out, 0, 0
	}
	items := p.filtered()
	maxRows := maxInt(room-len(out), 1)
	sel := clampInt(p.Selected, 0, maxInt(len(items)-1, 0))
	start := 0
	if sel >= maxRows {
		start = sel - maxRows + 1
	}
	if len(items) > maxRows {
		end := min(start+maxRows, len(items))
		out[1] = line1 + paint(th, "muted", false, fmt.Sprintf("  (%d-%d/%d)", start+1, end, len(items)))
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
		if pickerShowsDescription(it) {
			line += " " + paint(th, "muted", false, it.Description)
		}
		out = append(out, textutil.Truncate(line, inner))
	}
	if len(items) == 0 {
		filter := strings.TrimSpace(p.Filter)
		switch {
		case p.Kind == pickerKindResume:
			out = append(out, paint(th, "muted", false, "  (no matching sessions)"))
		case filter != "" && p.Kind != pickerKindEffort:
			out = append(out, paint(th, "muted", false,
				"  (no matching items) · Enter applies \""+filter+"\" as custom value"))
		case p.Kind != pickerKindEffort:
			out = append(out, paint(th, "muted", false,
				"  (no matching items) · type a custom ID · Enter to apply"))
		default:
			out = append(out, paint(th, "muted", false, "  (no matching items)"))
		}
	}
	return out, start, minInt(maxRows, len(items)-start)
}

func pickerShowsDescription(it pickerItem) bool {
	desc := strings.TrimSpace(it.Description)
	if desc == "" {
		return false
	}
	label := pickerFirstText(it.Label, it.ID)
	return !strings.EqualFold(desc, it.ID) && !strings.EqualFold(desc, label)
}
