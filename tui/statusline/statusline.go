// Package statusline builds Grok-compatible status line JSON payloads and runs
// external status_line.command scripts with bounded time and output.
package statusline

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/textutil"
)

const maxOutputBytes = 64 * 1024

// ModelInfo identifies the session's current model.
type ModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
}

// WorkspaceInfo describes the working directory and git branch.
type WorkspaceInfo struct {
	CurrentDir string `json:"current_dir"`
	Branch     string `json:"branch,omitempty"`
}

// ContextInfo reports current context window occupancy.
type ContextInfo struct {
	ContextWindowSize   *int `json:"context_window_size,omitempty"`
	UsedPercentage      *int `json:"used_percentage,omitempty"`
	RemainingPercentage *int `json:"remaining_percentage,omitempty"`
}

// TurnInfo describes the in-flight turn when a turn is running.
type TurnInfo struct {
	StartedAtMS *int64 `json:"started_at_ms,omitempty"`
}

// Payload is piped to the status line script as JSON on stdin.
type Payload struct {
	SchemaVersion int           `json:"schema_version"`
	Version       string        `json:"version"`
	SessionID     string        `json:"session_id"`
	SessionName   string        `json:"session_name,omitempty"`
	CWD           string        `json:"cwd"`
	Model         ModelInfo     `json:"model"`
	Workspace     WorkspaceInfo `json:"workspace"`
	ContextWindow ContextInfo   `json:"context_window"`
	Turn          *TurnInfo     `json:"turn,omitempty"`
	Trigger       string        `json:"trigger"`
}

// Run executes script via `sh -c` with payload on stdin and returns up to five
// sanitized ANSI lines. A script that prints nothing yields an empty slice.
// On 10s timeout it returns the `[status line: timed out]` placeholder line.
func Run(ctx context.Context, dir, script string, payload Payload, cols, rows, padding int) ([]string, error) {
	script = strings.TrimSpace(script)
	if script == "" {
		return nil, nil
	}
	if padding < 0 {
		padding = 0
	}
	if padding > 16 {
		padding = 16
	}
	if cols < 1 {
		cols = 80
	}
	if rows < 1 {
		rows = 1
	}
	payload.Trigger = strings.TrimSpace(payload.Trigger)
	if payload.Trigger == "" {
		payload.Trigger = "state"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	body = append(body, '\n')

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	sh, err := exec.LookPath("sh")
	if err != nil {
		sh = "/bin/sh"
	}
	cmd := exec.CommandContext(runCtx, sh, "-c", script)
	cmd.Stdin = bytes.NewReader(body)
	cmd.WaitDelay = time.Second

	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "BASH_ENV=") || strings.HasPrefix(kv, "ENV=") ||
			strings.HasPrefix(kv, "WF_SERVER_TOKEN=") || strings.HasPrefix(kv, "WF_TOKEN=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "COLUMNS="+strconv.Itoa(cols), "LINES="+strconv.Itoa(rows), "GIT_OPTIONAL_LOCKS=0")
	cmd.Env = env

	if dir != "" {
		if st, statErr := os.Stat(dir); statErr == nil && st.IsDir() {
			cmd.Dir = dir
		}
	}

	cw := &capWriter{max: maxOutputBytes, cancel: cancel}
	cmd.Stdout = cw
	runErr := cmd.Run()

	if runCtx.Err() != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return []string{"[status line: timed out]"}, nil
	}
	if cw.overflow {
		// Grok truncates past 64 KiB and stops the script; paint what we received.
		return sanitizeOutput(cw.buf.String(), padding), nil
	}
	if runErr != nil {
		return nil, runErr
	}
	return sanitizeOutput(cw.buf.String(), padding), nil
}

type capWriter struct {
	buf      strings.Builder
	n        int
	max      int
	overflow bool
	cancel   context.CancelFunc
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.n < w.max {
		remain := w.max - w.n
		if len(p) <= remain {
			w.buf.Write(p)
			w.n += len(p)
		} else {
			w.buf.Write(p[:remain])
			w.n = w.max
			w.overflow = true
			if w.cancel != nil {
				w.cancel()
			}
		}
	} else if !w.overflow {
		w.overflow = true
		if w.cancel != nil {
			w.cancel()
		}
	}
	return len(p), nil
}

// sanitizeOutput keeps SGR colors and printable text while dropping cursor
// motion, line-erase, and carriage-return escape sequences.
func sanitizeOutput(raw string, padding int) []string {
	clean := stripNonSGR(raw)
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "")
	clean = strings.TrimRight(clean, "\n")
	if strings.TrimSpace(clean) == "" {
		return nil
	}
	all := strings.Split(clean, "\n")
	if len(all) > 5 {
		more := len(all) - 4
		all = append(all[:4], "… "+strconv.Itoa(more)+" more")
	}
	indent := strings.Repeat(" ", padding)
	out := make([]string, 0, len(all))
	for _, l := range all {
		l = stripControlRunes(strings.TrimRight(l, " "))
		l = textutil.Truncate(l, 1024)
		out = append(out, indent+l+indent)
	}
	return out
}

func stripNonSGR(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != 0x1b {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 >= len(s) {
			break
		}
		switch s[i+1] {
		case '[': // CSI: keep only SGR (...m)
			j := i + 2
			for j < len(s) && (s[j] < '@' || s[j] > '~') {
				j++
			}
			if j < len(s) {
				if s[j] == 'm' {
					b.WriteString(s[i : j+1])
				}
				i = j + 1
			} else {
				i = len(s)
			}
		case ']': // OSC: drop through BEL or ST
			j := i + 2
			for j < len(s) {
				if s[j] == '\a' {
					j++
					break
				}
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
		default: // two-byte escape
			i += 2
		}
	}
	return b.String()
}

func stripControlRunes(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\x1b' || r == '\t' || (r >= 32 && r != 0x7f) || r >= 0x80 {
			return r
		}
		return -1
	}, s)
}
