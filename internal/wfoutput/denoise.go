package wfoutput

import (
	"fmt"
	"regexp"
	"strings"
)

// NoteKind names one normalization applied to the model-visible view.
type NoteKind string

const (
	NoteANSI        NoteKind = "ansi_stripped"
	NoteProgress    NoteKind = "progress_collapsed"
	NoteDuplicates  NoteKind = "duplicates_collapsed"
	NoteSpilled     NoteKind = "spilled"
	NoteSpillFailed NoteKind = "spill_failed"
)

// Note records a normalization or shaping decision.
type Note struct {
	Kind  NoteKind `json:"kind"`
	Count int      `json:"count,omitempty"`
}

// SpillRef identifies a spilled output file.
type SpillRef struct {
	Token   string `json:"token"`
	AbsPath string `json:"abs_path"`
	Bytes   int    `json:"bytes"`
}

// Shaped is the result of shaping one tool output.
type Shaped struct {
	ModelText string    `json:"model_text"`
	Spill     *SpillRef `json:"spill,omitempty"`
	Notes     []Note    `json:"notes,omitempty"`
}

// RecallReq is one recall request.
type RecallReq struct {
	Token      string  `json:"token"`
	Offset     int     `json:"offset,omitempty"`
	Limit      int     `json:"limit,omitempty"`
	Grep       *string `json:"grep,omitempty"`
	IgnoreCase bool    `json:"ignore_case,omitempty"`
	MaxMatches int     `json:"max_matches,omitempty"`
}

var (
	ansiOSC  = regexp.MustCompile("\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)")
	ansiCSI  = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	ansiMisc = regexp.MustCompile("\x1b[@-_]")
	ctrlRe   = regexp.MustCompile("[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]")
)

// denoise strips terminal noise from a model-visible view. Small outputs are
// returned untouched so source code is never rewritten by accident.
func denoise(text string, minBytes int) (string, []Note) {
	if len(text) < minBytes {
		return text, nil
	}
	var notes []Note
	stripped := ansiOSC.ReplaceAllString(text, "")
	stripped = ansiCSI.ReplaceAllString(stripped, "")
	stripped = ansiMisc.ReplaceAllString(stripped, "")
	if stripped != text {
		notes = append(notes, Note{Kind: NoteANSI})
	}

	hadCR := strings.ContainsRune(stripped, '\r')
	lines := strings.Split(stripped, "\n")
	for i, line := range lines {
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = line[idx+1:]
		}
		lines[i] = line
	}
	if hadCR {
		notes = append(notes, Note{Kind: NoteProgress})
	}

	cleaned := ctrlRe.ReplaceAllString(strings.Join(lines, "\n"), "")
	collapsed, dupCount := collapseDuplicates(strings.Split(cleaned, "\n"))
	if dupCount > 0 {
		notes = append(notes, Note{Kind: NoteDuplicates, Count: dupCount})
	}
	return collapsed, notes
}

// collapseDuplicates rewrites runs of three or more identical non-empty lines
// as "line ×N" and returns how many lines were hidden.
func collapseDuplicates(lines []string) (string, int) {
	var b strings.Builder
	hidden := 0
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && lines[j] == lines[i] {
			j++
		}
		run := j - i
		switch {
		case run >= 3 && strings.TrimSpace(lines[i]) != "":
			b.WriteString(lines[i])
			fmt.Fprintf(&b, " ×%d", run)
			hidden += run - 1
		default:
			for k := 0; k < run; k++ {
				if k > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(lines[i])
			}
		}
		if j < len(lines) {
			b.WriteByte('\n')
		}
		i = j
	}
	return b.String(), hidden
}

// lineCount counts logical lines, ignoring a trailing newline.
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}
