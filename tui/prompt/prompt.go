// Package prompt implements the TUI prompt editor helpers, per-session drafts
// and the permission / ask_user modals (issue 0824).
package prompt

import (
	"fmt"
	"strings"
)

// PasteLineThreshold is how many lines a paste needs before the editor shows
// the collapsed placeholder instead of the full text.
const PasteLineThreshold = 10

// MaxHistory is how many submitted prompts are kept per session.
const MaxHistory = 50

// KeyKind abstracts the keys the prompt layer understands.
type KeyKind int

const (
	KeyChar KeyKind = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyEnter
	KeyTab
	KeyEsc
	KeySpace
	KeyBackspace
)

// Key is one abstract key press.
type Key struct {
	Kind KeyKind
	Char rune
}

// DraftStore keeps per-session drafts and submit history. It is deliberately
// explicit (no globals) so tests can assert byte-for-byte draft retention
// across session switches.
type DraftStore struct {
	drafts     map[string]string
	history    map[string][]string
	cursor     map[string]int // -1 = editing current draft
	savedDraft map[string]string
	stash      map[string]string
}

// NewDraftStore returns an empty store.
func NewDraftStore() *DraftStore {
	return &DraftStore{
		drafts: map[string]string{}, history: map[string][]string{},
		cursor: map[string]int{}, savedDraft: map[string]string{}, stash: map[string]string{},
	}
}

// Set stores the full (unfolded) draft text for a session.
func (d *DraftStore) Set(sid, text string) {
	d.drafts[sid] = text
	d.cursor[sid] = -1
	delete(d.savedDraft, sid)
}

// Get returns the full draft text for a session.
func (d *DraftStore) Get(sid string) string { return d.drafts[sid] }

// LoadHistory sets the visible draft to a history entry without resetting the
// navigation cursor, so HistoryPrev and HistoryNext can walk the session history.
func (d *DraftStore) LoadHistory(sid, text string) {
	d.drafts[sid] = text
}

// Display returns the editor rendering for the draft: multi-line pastes over
// PasteLineThreshold lines collapse to "[Pasted N lines]" while the stored
// draft stays complete.
func (d *DraftStore) Display(sid string) string { return CollapseForDisplay(d.drafts[sid]) }

// Submit records the draft into the session history (bounded to MaxHistory),
// clears the draft and returns the full unexpanded text.
func (d *DraftStore) Submit(sid string) string {
	text := d.drafts[sid]
	if text != "" {
		h := append(d.history[sid], text)
		if len(h) > MaxHistory {
			h = h[len(h)-MaxHistory:]
		}
		d.history[sid] = h
	}
	d.drafts[sid] = ""
	d.cursor[sid] = -1
	delete(d.savedDraft, sid)
	return text
}

// HasStash reports whether sid currently holds a stashed draft (issue 0865).
func (d *DraftStore) HasStash(sid string) bool { return d.stash[sid] != "" }

// Stash implements git-stash style draft save/restore. A non-empty draft is
// stored and cleared; an empty draft pops the stash. restored is true when the
// composer now holds the previously stashed text.
func (d *DraftStore) Stash(sid string) (restored bool) {
	if text := d.drafts[sid]; text != "" {
		d.stash[sid] = text
		d.drafts[sid] = ""
		d.cursor[sid] = -1
		return false
	}
	if d.stash[sid] == "" {
		return false
	}
	d.drafts[sid] = d.stash[sid]
	delete(d.stash, sid)
	d.cursor[sid] = -1
	return true
}

// PopStash returns and clears the stashed draft, if any.
func (d *DraftStore) PopStash(sid string) (string, bool) {
	text := d.stash[sid]
	if text == "" {
		return "", false
	}
	delete(d.stash, sid)
	return text, true
}

// History returns the submitted prompts for a session (oldest first).
func (d *DraftStore) History(sid string) []string {
	h := d.history[sid]
	return append([]string(nil), h...)
}

// HistoryPrev walks back in the session history and loads that entry into the
// draft. It returns false when there is no older entry.
func (d *DraftStore) HistoryPrev(sid string) (string, bool) {
	h := d.history[sid]
	if len(h) == 0 {
		return "", false
	}
	cur, ok := d.cursor[sid]
	if !ok || cur == -1 {
		d.savedDraft[sid] = d.drafts[sid]
		cur = len(h)
	}
	if cur == 0 {
		return "", false
	}
	cur--
	d.cursor[sid] = cur
	d.drafts[sid] = h[cur]
	return h[cur], true
}

// HistoryNext walks forward in the session history. Past the newest entry it
// restores the in-progress draft saved when the history walk began.
func (d *DraftStore) HistoryNext(sid string) (string, bool) {
	h := d.history[sid]
	cur, ok := d.cursor[sid]
	if !ok || cur == -1 {
		return "", false
	}
	cur++
	if cur >= len(h) {
		d.cursor[sid] = -1
		d.drafts[sid] = d.savedDraft[sid]
		delete(d.savedDraft, sid)
		return d.drafts[sid], true
	}
	d.cursor[sid] = cur
	d.drafts[sid] = h[cur]
	return h[cur], true
}

// CollapseForDisplay replaces any run of more than PasteLineThreshold lines
// with a "[Pasted N lines]" placeholder. The returned string is display-only;
// drafts always keep the original text.
func CollapseForDisplay(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	var out []string
	i := 0
	for i < len(lines) {
		// Find the longest run starting at i that exceeds the threshold.
		if len(lines)-i > PasteLineThreshold {
			// Detect whether a paste block (consecutive lines without blank
			// separators) is present: treat every window > threshold starting
			// here as one block up to the next blank line or end.
			j := i
			for j < len(lines) && lines[j] != "" {
				j++
			}
			if j-i > PasteLineThreshold {
				out = append(out, fmt.Sprintf("[Pasted %d lines]", j-i))
				i = j
				continue
			}
		}
		out = append(out, lines[i])
		i++
	}
	return strings.Join(out, "\n")
}
