package app

// toggleRawMarkdown flips the vim-scrollback raw assistant Markdown view (0881).
func (m *Model) toggleRawMarkdown() {
	m.rawMarkdown = !m.rawMarkdown
	m.cache = m.newTranscriptCache()
	if m.rawMarkdown {
		m.setNotice("Raw markdown on")
		return
	}
	m.setNotice("Raw markdown off")
}
