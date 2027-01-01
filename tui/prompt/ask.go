package prompt

// AskOption is one option of an ask_user question.
type AskOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AskQuestion is one question from the server's ask_user tool.
type AskQuestion struct {
	ID          string      `json:"id"`
	Header      string      `json:"header,omitempty"`
	Question    string      `json:"question"`
	Options     []AskOption `json:"options,omitempty"`
	MultiSelect bool        `json:"multi_select,omitempty"`
	AllowCustom bool        `json:"allow_custom,omitempty"`
}

// AskAnswerItem is the answer to one question.
type AskAnswerItem struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected,omitempty"`
	Custom   *string  `json:"custom,omitempty"`
}

// AskSubmission is the final result of the ask modal.
type AskSubmission struct {
	Cancelled bool
	Answers   []AskAnswerItem
}

// AskModalModel is the pure state of the ask_user modal (one question per
// page, with optional custom text entry).
type AskModalModel struct {
	InteractionID string
	SessionID     string
	Questions     []AskQuestion
	Page          int
	Highlight     int // option index, or len(Options) for the custom item
	Checked       [][]bool
	Custom        []string
	CustomActive  bool
	Note          string
	Closed        bool
}

// NewAskModal builds an ask modal for the given questions.
func NewAskModal(interactionID, sessionID string, qs []AskQuestion) AskModalModel {
	m := AskModalModel{InteractionID: interactionID, SessionID: sessionID, Questions: qs}
	m.Checked = make([][]bool, len(qs))
	m.Custom = make([]string, len(qs))
	for i, q := range qs {
		m.Checked[i] = make([]bool, len(q.Options))
	}
	return m
}

// CloseByRemote dismisses the modal because another client answered.
func (m *AskModalModel) CloseByRemote() {
	if m.Closed {
		return
	}
	m.Closed = true
	m.Note = "Handled by another client"
}

func (m *AskModalModel) customSlot() int {
	if m.Page < len(m.Questions) && m.Questions[m.Page].AllowCustom {
		return len(m.Questions[m.Page].Options)
	}
	return -1
}

// HandleAskKey applies one key press. It returns the updated modal and a
// submission when the form completes or is cancelled. Closed modals ignore keys.
func HandleAskKey(m AskModalModel, key Key) (AskModalModel, *AskSubmission) {
	if m.Closed || len(m.Questions) == 0 {
		return m, nil
	}
	q := m.Questions[m.Page]

	if m.CustomActive {
		switch key.Kind {
		case KeyChar:
			m.Custom[m.Page] += string(key.Char)
		case KeySpace:
			m.Custom[m.Page] += " "
		case KeyBackspace:
			if r := []rune(m.Custom[m.Page]); len(r) > 0 {
				m.Custom[m.Page] = string(r[:len(r)-1])
			}
		case KeyEsc, KeyUp, KeyDown:
			// Exit custom text edit first without cancelling the survey.
			m.CustomActive = false
			return m, nil
		case KeyEnter, KeyTab:
			m.CustomActive = false
			return askAdvance(m)
		}
		return m, nil
	}

	switch key.Kind {
	case KeyEsc, KeyLeft:
		if m.Page > 0 {
			m.Page--
			m.Highlight = 0
			for i, c := range m.Checked[m.Page] {
				if c {
					m.Highlight = i
					break
				}
			}
			return m, nil
		}
		m.Closed = true
		return m, &AskSubmission{Cancelled: true}
	case KeyUp:
		if m.Highlight > 0 {
			m.Highlight--
		}
	case KeyDown:
		max := len(q.Options)
		if q.AllowCustom {
			max = len(q.Options) + 1
		}
		if m.Highlight < max-1 {
			m.Highlight++
		}
	case KeySpace:
		if m.Highlight < len(q.Options) {
			if q.MultiSelect {
				m.Checked[m.Page][m.Highlight] = !m.Checked[m.Page][m.Highlight]
			} else {
				m.selectSingle(m.Highlight)
			}
		}
	case KeyChar:
		if key.Char >= '1' && key.Char <= '9' {
			idx := int(key.Char - '1')
			if idx < len(q.Options) {
				if q.MultiSelect {
					m.Checked[m.Page][idx] = !m.Checked[m.Page][idx]
				} else {
					m.selectSingle(idx)
				}
			}
		}
	case KeyEnter, KeyTab:
		if q.AllowCustom && m.Highlight == len(q.Options) {
			m.CustomActive = true
			return m, nil
		}
		return askAdvance(m)
	}
	return m, nil
}

func (m *AskModalModel) selectSingle(idx int) {
	for i := range m.Checked[m.Page] {
		m.Checked[m.Page][i] = i == idx
	}
	m.Highlight = idx
}

// askAdvance commits the current page and either moves to the next question or
// submits the whole form.
func askAdvance(m AskModalModel) (AskModalModel, *AskSubmission) {
	q := m.Questions[m.Page]
	// Single-select without an explicit choice defaults to the highlighted
	// option when the user presses Enter on it.
	if !q.MultiSelect && m.Highlight < len(q.Options) {
		any := false
		for _, c := range m.Checked[m.Page] {
			if c {
				any = true
				break
			}
		}
		if !any {
			m.Checked[m.Page][m.Highlight] = true
		}
	}
	if m.Page < len(m.Questions)-1 {
		m.Page++
		m.Highlight = 0
		return m, nil
	}
	sub := &AskSubmission{}
	for i, qq := range m.Questions {
		item := AskAnswerItem{ID: qq.ID}
		for j, opt := range qq.Options {
			if j < len(m.Checked[i]) && m.Checked[i][j] {
				item.Selected = append(item.Selected, opt.Label)
			}
		}
		if c := m.Custom[i]; c != "" {
			cc := c
			item.Custom = &cc
		}
		sub.Answers = append(sub.Answers, item)
	}
	m.Closed = true
	return m, sub
}
