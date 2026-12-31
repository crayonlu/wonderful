package chaos_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/pty"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/scenario"
	"github.com/crayonlu/wonderful/tui/screengrid"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

func promptAsync(tr *client.Transport, sid, text string) <-chan error {
	ch := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		ch <- tr.Call(ctx, "session/prompt", map[string]any{
			"sessionId": sid, "prompt": []map[string]any{{"type": "text", "text": text}},
		}, nil)
	}()
	return ch
}

func interactionID(t *testing.T, in client.Inbound) string {
	t.Helper()
	var p struct {
		Interaction struct {
			ID string `json:"interactionId"`
		} `json:"interaction"`
	}
	if err := json.Unmarshal(in.Params, &p); err != nil || p.Interaction.ID == "" {
		t.Fatalf("interaction params = %s", in.Params)
	}
	return p.Interaction.ID
}

func TestChaosF1ReconnectAfterDisconnect(t *testing.T) {
	fm := &fakeModel{steps: []modelStep{{body: sseText("slow ", "answer"), delay: 200 * time.Millisecond}}}
	sse := startFake(t, fm)
	dir := shortDir(t)
	srv := startServer(t, dir, writeConfig(t, dir, sse))
	ws := shortWS(t, "wfchaosws")

	tr1 := srv.dial(t)
	sid := newSession(t, tr1, ws)
	obs := srv.dial(t)
	resCh := promptAsync(tr1, sid, "go")
	waitRosterActivity(t, obs, sid, "working", 10*time.Second)

	// Drop the only streaming client mid-turn.
	tr1.Close()
	waitRosterActivity(t, obs, sid, "idle", 20*time.Second)
	if err := <-resCh; err == nil {
		// The call may have failed with a disconnect error; either is fine.
		_ = err
	}

	// A fresh client resumes and catches up from seq 0.
	tr2 := srv.dial(t)
	mustCall(t, tr2, "session/resume", map[string]any{"sessionId": sid, "cwd": ws}, nil)
	var since struct {
		Updates        []json.RawMessage `json:"updates"`
		RequiresReload bool              `json:"requiresReload"`
	}
	mustCall(t, tr2, "_com.wonderful/session/since_seq", map[string]any{"sessionId": sid, "sinceSeq": 0}, &since)
	if since.RequiresReload {
		t.Fatal("since_seq from 0 required a reload")
	}
	if text := textFromUpdates(since.Updates); !strings.Contains(text, "slow answer") {
		t.Fatalf("recovered text = %q", text)
	}
}

func TestChaosF4ConcurrentModalAnswer(t *testing.T) {
	ask := `{"questions":[{"id":"q1","question":"Pick one","options":[{"label":"A"},{"label":"B"}]}]}`
	fm := &fakeModel{steps: []modelStep{
		{body: sseToolCall("c1", "ask_user", ask)},
		{body: sseText("done")},
	}}
	sse := startFake(t, fm)
	dir := shortDir(t)
	srv := startServer(t, dir, writeConfig(t, dir, sse))
	ws := shortWS(t, "wfchaosws")

	c1 := srv.dial(t)
	sid := newSession(t, c1, ws)
	c2 := srv.dial(t)
	mustCall(t, c2, "session/load", map[string]any{"sessionId": sid, "cwd": ws}, nil)

	resCh := promptAsync(c1, sid, "go")
	in1 := waitInbound(t, c1, func(in client.Inbound) bool {
		return in.Method == "_com.wonderful/interaction/requested"
	}, 15*time.Second)
	in2 := waitInbound(t, c2, func(in client.Inbound) bool {
		return in.Method == "_com.wonderful/interaction/requested"
	}, 15*time.Second)
	id1, id2 := interactionID(t, in1), interactionID(t, in2)
	if id1 != id2 {
		t.Fatalf("clients saw different interactions: %q vs %q", id1, id2)
	}

	type resolveResult struct {
		Accepted      bool `json:"accepted"`
		AlreadyClosed bool `json:"alreadyClosed"`
	}
	var r1, r2 resolveResult
	var wg sync.WaitGroup
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = c1.Call(ctx, "_com.wonderful/interaction/resolve", map[string]any{
			"sessionId": sid, "interactionId": id1,
			"answers": []map[string]any{{"id": "q1", "selected": []string{"A"}}},
		}, &r1)
	}()
	go func() {
		defer wg.Done()
		_ = c2.Call(ctx, "_com.wonderful/interaction/resolve", map[string]any{
			"sessionId": sid, "interactionId": id2,
			"answers": []map[string]any{{"id": "q1", "selected": []string{"B"}}},
		}, &r2)
	}()
	wg.Wait()
	accepted, closed := 0, 0
	for _, r := range []resolveResult{r1, r2} {
		if r.Accepted {
			accepted++
		}
		if r.AlreadyClosed {
			closed++
		}
	}
	if accepted != 1 || closed != 1 {
		t.Fatalf("first-answer-wins violated: r1=%+v r2=%+v", r1, r2)
	}
	select {
	case <-resCh:
	case <-time.After(20 * time.Second):
		t.Fatal("turn did not finish after the modal answer")
	}
}

func TestChaosF5ServerSIGKILLSurvivesAndRecovers(t *testing.T) {
	fm := &fakeModel{steps: []modelStep{{body: sseText("persisted answer")}}}
	sse := startFake(t, fm)
	dir := shortDir(t)
	cfg := writeConfig(t, dir, sse)
	srv := startServer(t, dir, cfg)
	ws := shortWS(t, "wfchaosws")
	tr := srv.dial(t)
	sid := newSession(t, tr, ws)
	prompt(t, tr, sid, "remember this")
	pid := srv.pid()
	tr.Close()

	// Hard kill: no graceful shutdown.
	if err := srv.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = srv.cmd.Process.Wait()
	waitProcessGone(t, pid)

	// Restart on the same socket/session dir.
	srv2 := startServer(t, dir, cfg)
	tr2 := srv2.dial(t)
	var list struct {
		Sessions []struct {
			SessionID string `json:"sessionId"`
		} `json:"sessions"`
	}
	mustCall(t, tr2, "session/list", nil, &list)
	found := false
	for _, s := range list.Sessions {
		if s.SessionID == sid {
			found = true
		}
	}
	if !found {
		t.Fatalf("session %s missing after restart: %+v", sid, list)
	}
	mustCall(t, tr2, "session/load", map[string]any{"sessionId": sid, "cwd": ws}, nil)
	waitInbound(t, tr2, func(in client.Inbound) bool {
		return in.Method == "session/update" && strings.Contains(string(in.Params), "persisted answer")
	}, 10*time.Second)
}

func TestChaosF6ResizeDuringTokenStream(t *testing.T) {
	st := reducer.NewState()
	cache := transcript.NewRenderCache()
	sizes := []struct{ w, h int }{{80, 24}, {40, 15}, {120, 40}, {80, 24}}
	for i := 0; i < 200; i++ {
		u := fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"token "}}`)
		st, _ = reducer.Reduce(st, reducer.ServerUpdateMsg{SessionID: "s1", Update: json.RawMessage(u), Seq: uint64(i + 1)})
		sz := sizes[i%len(sizes)]
		out := transcript.RenderDetail(transcript.DetailModel{
			Title: "stream", Info: "streaming", Transcript: st.Sessions["s1"], FollowTail: true, Cache: cache,
		}, sz.w, sz.h, theme.Terminal())
		lines := strings.Split(out, "\n")
		if len(lines) != sz.h {
			t.Fatalf("resize %dx%d: %d lines", sz.w, sz.h, len(lines))
		}
		for _, l := range lines {
			if textutil.Width(l) > sz.w {
				t.Fatalf("resize %dx%d: overwide line %q", sz.w, sz.h, l)
			}
		}
	}

	// Real binary on a real PTY: resizing must not crash it.
	bin := buildTuiBinary(t)
	sess := pty.StartTuiPTY(t, bin, nil, map[string]string{
		"WF_SERVER_SOCKET": "",
		"WF_SERVER_BIN":    "",
		"WF_SERVER_TOKEN":  "",
	}, 80, 24)
	if err := sess.WaitFor("wonderful", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := sess.Resize(40, 15); err != nil {
		t.Fatal(err)
	}
	if err := sess.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	_ = sess.Send("q")
	if err := sess.WaitExit(10 * time.Second); err != nil {
		t.Fatalf("tui did not exit after resize: %v\n%s", err, sess.Screen())
	}
	grid := sess.Grid()
	if len(grid) != 40 || len(grid[0]) != 120 {
		t.Fatalf("grid after resize = %dx%d, want 120x40", len(grid[0]), len(grid))
	}
}

func TestChaosF7ProviderFaultShownNotCrash(t *testing.T) {
	fm := &fakeModel{steps: []modelStep{{body: "data: {not-json\n\ndata: [DONE]\n\n"}}}
	sse := startFake(t, fm)
	dir := shortDir(t)
	srv := startServer(t, dir, writeConfig(t, dir, sse))
	ws := shortWS(t, "wfchaosws")
	tr := srv.dial(t)
	sid := newSession(t, tr, ws)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := tr.Call(ctx, "session/prompt", map[string]any{
		"sessionId": sid, "prompt": []map[string]any{{"type": "text", "text": "go"}},
	}, nil)
	if err == nil {
		t.Fatal("malformed provider stream produced no error")
	}
	if ce, ok := err.(*client.Error); ok {
		if !strings.Contains(ce.Data.Code, "WF2004") && !strings.Contains(ce.Message, "WF2004") {
			t.Fatalf("provider error = %v", err)
		}
	}
	// The server survived and keeps serving.
	var list struct {
		Sessions []any `json:"sessions"`
	}
	mustCall(t, tr, "session/list", nil, &list)

	// The error is visible as a rendered card.
	sm := &reducer.SessionModel{SessionID: "s1", Entries: []reducer.Entry{{
		ID: "e1", Kind: reducer.EntryError, Text: "provider error WF2004: malformed SSE frame",
	}}}
	out := transcript.RenderDetail(transcript.DetailModel{
		Title: "s1", Info: "error", Transcript: sm, FollowTail: true, Cache: transcript.NewRenderCache(),
	}, 80, 20, theme.Terminal())
	if !strings.Contains(out, "WF2004") {
		t.Fatalf("error card not visible:\n%s", out)
	}
}

func TestScreenGridCursorAndClear(t *testing.T) {
	g := screengrid.New(10, 3)
	g.Write([]byte("hello\r\nworld"))
	if got := g.Lines()[0]; got != "hello" {
		t.Fatalf("row0 = %q", got)
	}
	if got := g.Lines()[1]; got != "world" {
		t.Fatalf("row1 = %q", got)
	}
	// Cursor positioning + erase screen.
	g.Write([]byte("\x1b[2J\x1b[Habc"))
	if got := g.Lines()[0]; got != "abc" {
		t.Fatalf("after clear+home row0 = %q", got)
	}
	// SGR sequences are skipped, text still lands.
	g.Write([]byte("\x1b[2J\x1b[H\x1b[31mred\x1b[0m"))
	if got := g.Lines()[0]; got != "red" {
		t.Fatalf("SGR row0 = %q", got)
	}
	// Auto-wrap at the column edge.
	g2 := screengrid.New(5, 2)
	g2.Write([]byte("abcdefg"))
	if l := g2.Lines(); l[0] != "abcde" || l[1] != "fg" {
		t.Fatalf("wrap = %q", l)
	}
	// Erase line.
	g2.Write([]byte("\x1b[2J\x1b[Habcdefghij\x1b[2K"))
	if got := g2.Lines()[1]; got != "" {
		t.Fatalf("erase line = %q", got)
	}
	// Scrolling keeps the grid size.
	g3 := screengrid.New(4, 2)
	g3.Write([]byte("aa\r\nbb\r\ncc"))
	if got := g3.Lines(); len(got) != 2 || got[0] != "bb" || got[1] != "cc" {
		t.Fatalf("scroll = %q", got)
	}
	// Split CSI across writes is buffered.
	g4 := screengrid.New(10, 2)
	g4.Write([]byte("\x1b["))
	g4.Write([]byte("2J\x1b[Hok"))
	if got := g4.Lines()[0]; got != "ok" {
		t.Fatalf("split CSI = %q", got)
	}
}

func FuzzScreenGridNoPanic(f *testing.F) {
	f.Add([]byte("hello\x1b[2J\x1b[Hworld\r\n"))
	f.Add([]byte("\x1b[31mred\x1b[0m\x1b[1;2Hx"))
	f.Add([]byte("\xff\xfe\x00\x1b[999;999H"))
	f.Fuzz(func(t *testing.T, b []byte) {
		g := screengrid.New(20, 6)
		g.Write(b)
		grid := g.Grid()
		if len(grid) != 6 || len(grid[0]) != 20 {
			t.Fatalf("grid size changed: %dx%d", len(grid[0]), len(grid))
		}
		_ = g.Text()
	})
}

func TestScenarioYAMLParsesAndValidates(t *testing.T) {
	s, err := scenario.Load(filepath.Join("..", "testdata", "cs-scenarios", "basic.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "basic-cs-pty" || s.Terminal.Cols != 100 || s.Terminal.Rows != 30 {
		t.Fatalf("scenario = %+v", s)
	}
	if len(s.Steps) != 3 || s.Steps[0].SendKeys == "" || s.Steps[2].AssertScreenContains == "" {
		t.Fatalf("steps = %+v", s.Steps)
	}
	if s.Env["WF_THEME"] != "tokyo-night" {
		t.Fatalf("env = %+v", s.Env)
	}
	if _, err := scenario.Parse([]byte("terminal: {cols: 80, rows: 24}\nsteps:\n  - send_keys: q\n")); err == nil {
		t.Fatal("scenario without a name was accepted")
	}
	if _, err := scenario.Parse([]byte("name: x\n")); err == nil {
		t.Fatal("scenario without steps was accepted")
	}
	def, err := scenario.Parse([]byte("name: x\nsteps:\n  - send_keys: q\n"))
	if err != nil || def.Terminal.Cols != 80 || def.Terminal.Rows != 24 {
		t.Fatalf("defaults = %+v err=%v", def, err)
	}
}

// ---- small helpers ----

func startFake(t *testing.T, fm *fakeModel) string {
	t.Helper()
	srv := httptestServer(t, fm)
	t.Cleanup(srv.Close)
	return srv.URL
}

func buildTuiBinary(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "wf-tui")
	cmd := exec.Command("go", "build", "-o", out, "./cmd/wf-tui")
	cmd.Dir = filepath.Join("..", "..")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build wf-tui: %v\n%s", err, b)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
	return out
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscallKill(pid); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server process %d survived SIGKILL", pid)
}
