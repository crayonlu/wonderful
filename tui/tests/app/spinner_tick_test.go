package app_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/view"
)

// pushRPCServer is a minimal wf.server.v1 server that can push notifications
// to a connected client on demand without answering a client request first.
type pushRPCServer struct {
	t    *testing.T
	ln   net.Listener
	mu   sync.Mutex
	conn net.Conn
}

func startPushRPCServer(t *testing.T) *pushRPCServer {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wfspin")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = ln.Close()
		_ = os.RemoveAll(dir)
	})
	s := &pushRPCServer{t: t, ln: ln}
	go s.serve()
	return s
}

func (s *pushRPCServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conn = conn
		s.mu.Unlock()
		go s.handle(conn)
	}
}

func (s *pushRPCServer) handle(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return
		}
		buf := make([]byte, binary.BigEndian.Uint32(hdr[:]))
		if _, err := io.ReadFull(br, buf); err != nil {
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(buf, &req) != nil || len(req.ID) == 0 {
			continue
		}
		var result any = map[string]any{}
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": 1,
				"serverInfo":      map[string]any{"binaryVersion": "test", "pid": 1},
			}
		case "session/list":
			result = map[string]any{"sessions": []map[string]any{{"sessionId": "s1"}}}
		case "_com.wonderful/roster/subscribe":
			result = map[string]any{"entries": []map[string]any{{
				"sessionId": "s1", "title": "s1", "activity": "idle",
			}}}
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		s.mu.Lock()
		var out [4]byte
		binary.BigEndian.PutUint32(out[:], uint32(len(body)))
		_, err := conn.Write(append(out[:], body...))
		s.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (s *pushRPCServer) notify(method string, params any) {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	s.mu.Lock()
	defer s.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for s.conn == nil && time.Now().Before(deadline) {
		s.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		s.mu.Lock()
	}
	if s.conn == nil {
		s.t.Error("client never connected to push server")
		return
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(body)))
	_, _ = s.conn.Write(append(hdr[:], body...))
}

// spinnerProbe observes rendered frames from inside Bubble Tea's render loop
// so tests never race by calling Model.View from another goroutine.
type spinnerProbe struct {
	m       *app.Model
	mu      sync.Mutex
	screens []string
}

func (p *spinnerProbe) Init() tea.Cmd { return p.m.Init() }

func (p *spinnerProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := p.m.Update(msg)
	return p, cmd
}

func (p *spinnerProbe) View() tea.View {
	v := p.m.View()
	p.mu.Lock()
	p.screens = append(p.screens, ansi.Strip(v.Content))
	p.mu.Unlock()
	return v
}

func (p *spinnerProbe) workingSpinners(since int) map[string]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]bool{}
	if since > len(p.screens) {
		since = len(p.screens)
	}
	for _, s := range p.screens[since:] {
		for _, r := range []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"} {
			if strings.Contains(s, r+" Working · ") {
				out[r] = true
			}
		}
	}
	return out
}

func (p *spinnerProbe) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.screens)
}

// Server-driven activity changes alone (no key, mouse, or focus events) must
// keep the working spinner animating and restart it after a non-working blip
// such as working -> needs_input -> working.
func TestWorkingSpinnerRunsWithoutTerminalInput(t *testing.T) {
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "tui.toml"))
	t.Setenv("WF_TUI_DEBUG_LOG", "")
	rpc := startPushRPCServer(t)
	sock := rpc.ln.Addr().String()

	m := app.New(app.Config{
		SocketPath: sock,
		Size:       view.Size{Width: 100, Height: 30},
	})
	t.Cleanup(func() { _ = m.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	p := &spinnerProbe{m: m}
	prog := tea.NewProgram(p, tea.WithContext(ctx), tea.WithInput(bytes.NewReader(nil)), tea.WithOutput(io.Discard), tea.WithWindowSize(100, 30))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = prog.Run()
	}()
	t.Cleanup(func() {
		prog.Kill()
		<-done
	})

	waitCtx, waitCancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer waitCancel()
	if _, err := m.Transport().WaitReady(waitCtx); err != nil {
		t.Fatalf("transport not ready: %v", err)
	}
	time.Sleep(400 * time.Millisecond) // let initial sync settle on idle roster
	m.SelectSession("s1")

	pushRoster := func(activity string) {
		rpc.notify("_com.wonderful/roster/changed", map[string]any{
			"upserted": []map[string]any{{
				"sessionId": "s1", "title": "s1", "activity": activity,
			}},
		})
	}

	pushRoster("working")
	mark := p.len()
	time.Sleep(1200 * time.Millisecond)
	if got := len(p.workingSpinners(mark)); got < 3 {
		t.Fatalf("initial working spinner frames = %d, want >= 3 without any input events", got)
	}

	pushRoster("needs_input")
	time.Sleep(500 * time.Millisecond) // let any in-flight tick drain
	pushRoster("working")
	mark = p.len()
	time.Sleep(1200 * time.Millisecond)
	if got := len(p.workingSpinners(mark)); got < 3 {
		t.Fatalf("restarted working spinner frames = %d, want >= 3 after inbound needs_input -> working", got)
	}
}
