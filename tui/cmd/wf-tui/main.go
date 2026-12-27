// wf-tui is the standalone TUI client (ADR 0007): it consumes only the
// wf.server.v1 wire protocol, never engine internals.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/crayonlu/wonderful/tui/app"
)

type keyEvent struct {
	key string
	r   rune
}

func main() {
	a, err := app.New(app.Config{
		Theme:     os.Getenv("WF_THEME"),
		ServerBin: os.Getenv("WF_SERVER_BIN"),
	})
	if err != nil {
		// Degraded mode: still render the dashboard so the terminal stays
		// usable and the failure is visible instead of crashing.
		a = app.NewOffline(err.Error())
	}
	defer a.Close()

	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wf-tui:", err)
		os.Exit(1)
	}
	defer term.Restore(fd, old)
	fmt.Print("\x1b[?1049h\x1b[?25l")       // alternate screen, hide cursor
	defer fmt.Print("\x1b[?1049l\x1b[?25h") // restore on exit

	keys := make(chan keyEvent, 64)
	go readKeys(bufio.NewReader(os.Stdin), keys)

	// Draw the first frame immediately so a quick quit still shows the UI.
	draw(a.Frame())
	last := a.Frame()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case k := <-keys:
			a.HandleKey(k.key, k.r)
		case <-ticker.C:
			a.Drain()
		}
		if a.Quit() {
			return
		}
		if w, h, err := term.GetSize(fd); err == nil {
			a.Resize(w, h)
		}
		frame := a.Frame()
		if frame != last {
			draw(frame)
			last = frame
		}
	}
}

// draw writes one frame without ever filling the last terminal column (a full
// last column makes terminals auto-wrap and scroll the top line away). Each
// line is trimmed and followed by an erase-to-end-of-line.
func draw(frame string) {
	fmt.Print("\x1b[H")
	lines := strings.Split(frame, "\n")
	for i, l := range lines {
		fmt.Print(strings.TrimRight(l, " "))
		fmt.Print("\x1b[K")
		if i < len(lines)-1 {
			fmt.Print("\r\n")
		}
	}
}

// readKeys decodes a narrow key vocabulary: arrows, paging, enter, esc, tab,
// backspace, Ctrl+C/X/G and printable UTF-8 runes.
func readKeys(r *bufio.Reader, out chan<- keyEvent) {
	for {
		b, err := r.ReadByte()
		if err != nil {
			return
		}
		if b == 0x1b {
			time.Sleep(15 * time.Millisecond)
			if r.Buffered() > 0 {
				b1, _ := r.ReadByte()
				if b1 == '[' && r.Buffered() > 0 {
					b2, _ := r.ReadByte()
					switch b2 {
					case 'A':
						out <- keyEvent{key: "up"}
						continue
					case 'B':
						out <- keyEvent{key: "down"}
						continue
					case 'H':
						out <- keyEvent{key: "home"}
						continue
					case 'F':
						out <- keyEvent{key: "end"}
						continue
					case 'Z':
						out <- keyEvent{key: "tab"}
						continue
					case '5', '6':
						if r.Buffered() > 0 {
							_, _ = r.ReadByte() // '~'
						}
						if b2 == '5' {
							out <- keyEvent{key: "pageup"}
						} else {
							out <- keyEvent{key: "pagedown"}
						}
						continue
					}
				}
			}
			out <- keyEvent{key: "esc"}
			continue
		}
		switch b {
		case 0x03:
			out <- keyEvent{key: "ctrl+c"}
		case 0x18:
			out <- keyEvent{key: "ctrl+x"}
		case 0x07:
			out <- keyEvent{key: "ctrl+g"}
		case '\r', '\n':
			out <- keyEvent{key: "enter"}
		case 0x7f, 0x08:
			out <- keyEvent{key: "backspace"}
		case '\t':
			out <- keyEvent{key: "tab"}
		case ' ':
			out <- keyEvent{key: "space", r: ' '}
		default:
			if b < 0x20 {
				continue
			}
			r := decodeRune(b, r)
			out <- keyEvent{r: r}
		}
	}
}

func decodeRune(first byte, r *bufio.Reader) rune {
	n := 0
	switch {
	case first&0x80 == 0:
		return rune(first)
	case first&0xE0 == 0xC0:
		n = 1
	case first&0xF0 == 0xE0:
		n = 2
	case first&0xF8 == 0xF0:
		n = 3
	default:
		return '?'
	}
	buf := []byte{first}
	for i := 0; i < n && r.Buffered() > 0; i++ {
		next, err := r.ReadByte()
		if err != nil {
			break
		}
		buf = append(buf, next)
	}
	runes := []rune(string(buf))
	if len(runes) == 0 {
		return '?'
	}
	return runes[0]
}
