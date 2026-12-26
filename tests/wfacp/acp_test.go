package wfacp_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfacp"
	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// stream runs one ACP server and lets the caller write requests and read lines.
type stream struct {
	t   *testing.T
	pw  *io.PipeWriter
	col *syncCollector
	srv *wfacp.Server
}

type syncCollector struct {
	mu    sync.Mutex
	lines []string
}

func (c *syncCollector) add(l string) {
	c.mu.Lock()
	c.lines = append(c.lines, l)
	c.mu.Unlock()
}

func (c *syncCollector) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.lines...)
}

func startStream(t *testing.T, p wfacp.Prompter) *stream {
	t.Helper()
	srv := wfacp.New(p)
	pr, pw := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(context.Background(), pr, outW)
		_ = outW.Close()
	}()
	col := &syncCollector{}
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64<<10), 8<<20)
		for sc.Scan() {
			col.add(sc.Text())
		}
	}()
	t.Cleanup(func() {
		_ = pw.Close()
		<-done
		_ = outR.Close()
	})
	return &stream{t: t, pw: pw, col: col, srv: srv}
}

func (s *stream) send(line string) {
	s.t.Helper()
	_, err := s.pw.Write([]byte(line + "\n"))
	if err != nil {
		s.t.Fatalf("write: %v", err)
	}
}

// newSession creates a session and returns its id.
func (s *stream) newSession() string {
	s.send(`{"jsonrpc":"2.0","id":900,"method":"session/new","params":{}}`)
	m := s.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "900" }, 2*time.Second)
	if m == nil {
		s.t.Fatal("no session/new response")
	}
	return m["result"].(map[string]any)["sessionId"].(string)
}

func (s *stream) waitFor(pred func(map[string]any) bool, timeout time.Duration) map[string]any {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, l := range s.col.snapshot() {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil && pred(m) {
				return m
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	return nil
}

func (s *stream) all() []string { return s.col.snapshot() }

func fmtAny(v any) string {
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}

func promptReq(id int, sid, text string) string {
	return `{"jsonrpc":"2.0","id":` + itoa(id) + `,"method":"session/prompt","params":{"sessionId":"` + sid + `","prompt":[{"type":"text","text":"` + text + `"}]}}`
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestInitializeCapabilities(t *testing.T) {
	st := startStream(t, nil)
	st.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	m := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "1" }, 2*time.Second)
	if m == nil {
		t.Fatalf("no initialize response: %v", st.all())
	}
	res := m["result"].(map[string]any)
	if res["protocolVersion"].(float64) != 1 {
		t.Fatalf("protocolVersion = %v", res["protocolVersion"])
	}
	caps := res["agentCapabilities"].(map[string]any)
	if caps["promptCapabilities"].(map[string]any)["text"] != true {
		t.Fatalf("capabilities = %v", caps)
	}
	sm := res["x_wf"].(map[string]any)["sessionMethods"].([]any)
	if len(sm) != 5 {
		t.Fatalf("sessionMethods = %v", sm)
	}
	var sawResolve bool
	for _, m := range sm {
		if m == "session/approval_resolve" {
			sawResolve = true
		}
	}
	if !sawResolve {
		t.Fatalf("sessionMethods missing session/approval_resolve: %v", sm)
	}
}

// AC-2: session/update notifications arrive in event order and before the
// prompt response.
func TestPromptStreamsOrderedUpdates(t *testing.T) {
	p := func(ctx context.Context, sid string, text string, emit func(wfcore.AgentEvent)) (wfcore.ExitKind, error) {
		emit(wfcore.TextDelta{Text: "hel"})
		emit(wfcore.ToolStarted{ID: "t1", Name: "read"})
		emit(wfcore.TextDelta{Text: "lo"})
		return wfcore.ExitStop, nil
	}
	st := startStream(t, p)
	sid := st.newSession()
	st.send(promptReq(11, sid, "hi"))
	resp := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "11" }, 2*time.Second)
	if resp == nil {
		t.Fatal("no prompt response")
	}
	time.Sleep(20 * time.Millisecond)
	lines := st.all()
	idxResp := -1
	var texts []string
	tools := 0
	for i, l := range lines {
		m := parseLineT(t, l)
		if fmtAny(m["id"]) == "11" {
			idxResp = i
			continue
		}
		if m["method"] == "session/update" {
			if idxResp != -1 {
				t.Fatalf("session/update after prompt response at %d", i)
			}
			u := m["params"].(map[string]any)["update"].(map[string]any)
			switch u["sessionUpdate"] {
			case "agent_message_chunk":
				texts = append(texts, u["content"].(map[string]any)["text"].(string))
			case "tool_call":
				tools++
			}
		}
	}
	if strings.Join(texts, "|") != "hel|lo" || tools != 1 {
		t.Fatalf("order broken: texts=%v tools=%d", texts, tools)
	}
	if resp["result"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatalf("stopReason = %v", resp["result"])
	}
}

// AC-3: after session/cancel no session/update is emitted for that turn.
func TestCancelDropsLateUpdates(t *testing.T) {
	started := make(chan struct{}, 1)
	p := func(ctx context.Context, sid string, text string, emit func(wfcore.AgentEvent)) (wfcore.ExitKind, error) {
		started <- struct{}{}
		<-ctx.Done()
		// Simulate a provider that delivers one late delta after cancellation.
		emit(wfcore.TextDelta{Text: "LATE"})
		return wfcore.ExitInterrupted, nil
	}
	st := startStream(t, p)
	sid := st.newSession()
	st.send(promptReq(20, sid, "hi"))
	<-started
	st.send(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"` + sid + `"}}`)
	resp := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "20" }, 3*time.Second)
	if resp == nil {
		t.Fatal("cancelled prompt never resolved")
	}
	if resp["result"].(map[string]any)["stopReason"] != "cancelled" {
		t.Fatalf("stopReason = %v, want cancelled", resp["result"])
	}
	for _, l := range st.all() {
		if m := parseLineT(t, l); m["method"] == "session/update" {
			t.Fatalf("session/update after cancel: %s", l)
		}
	}
}

func TestJSONRPCErrorCodes(t *testing.T) {
	st := startStream(t, func(ctx context.Context, sid, text string, emit func(wfcore.AgentEvent)) (wfcore.ExitKind, error) {
		return "", io.ErrUnexpectedEOF
	})
	st.send(`{"jsonrpc":"2.0","id":30,"method":"session/unknown","params":{}}`)
	m := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "30" }, 2*time.Second)
	if m == nil || m["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("unknown method = %v", m)
	}
	sid := st.newSession()
	st.send(promptReq(31, sid, "boom"))
	m = st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "31" }, 2*time.Second)
	if m == nil || m["error"].(map[string]any)["code"].(float64) != -32603 {
		t.Fatalf("handler failure = %v", m)
	}
	// Unknown session is a handler failure too.
	st.send(promptReq(32, "does-not-exist", "x"))
	m = st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "32" }, 2*time.Second)
	if m == nil || m["error"].(map[string]any)["code"].(float64) != -32603 {
		t.Fatalf("unknown session = %v", m)
	}
}

// AC-5: AgentEvent -> session/update mapping matches a byte-for-byte golden.
func TestUpdateMappingGolden(t *testing.T) {
	events := []wfcore.AgentEvent{
		wfcore.TextDelta{Text: "hello"},
		wfcore.TextDelta{Text: ""},
		wfcore.ToolStarted{ID: "call-1", Name: "read"},
		wfcore.ToolFinished{ID: "call-1", Name: "read", OK: true},
		wfcore.ToolFinished{ID: "call-2", Name: "write", OK: false},
		wfcore.AgentTurnFinished{},
	}
	var out bytes.Buffer
	for _, ev := range events {
		u, ok := wfacp.MapEvent(ev)
		if !ok {
			out.WriteString("SKIP\n")
			continue
		}
		b, _ := json.Marshal(u)
		out.Write(b)
		out.WriteByte('\n')
	}
	path := filepath.Join("..", "..", "internal", "wfacp", "map.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	golden, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(golden, out.Bytes()) {
		t.Fatalf("mapping differs from golden:\n%s", out.String())
	}
}

// AC-6: two prompts on the same session run strictly one after the other.
func TestSessionPromptsSerialize(t *testing.T) {
	var mu sync.Mutex
	inFlight := 0
	p := func(ctx context.Context, sid string, text string, emit func(wfcore.AgentEvent)) (wfcore.ExitKind, error) {
		mu.Lock()
		inFlight++
		if inFlight > 1 {
			mu.Unlock()
			t.Errorf("two prompts ran concurrently on one session")
		}
		mu.Unlock()
		emit(wfcore.TextDelta{Text: text + "-start"})
		time.Sleep(60 * time.Millisecond)
		emit(wfcore.TextDelta{Text: text + "-end"})
		mu.Lock()
		inFlight--
		mu.Unlock()
		return wfcore.ExitStop, nil
	}
	st := startStream(t, p)
	sid := st.newSession()
	st.send(promptReq(41, sid, "A"))
	st.send(promptReq(42, sid, "B"))
	r1 := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "41" }, 3*time.Second)
	r2 := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "42" }, 3*time.Second)
	if r1 == nil || r2 == nil {
		t.Fatal("both prompts must resolve")
	}
	time.Sleep(20 * time.Millisecond)
	lines := st.all()
	var texts []string
	seenBBeforeResponseA := false
	seenRespA := false
	for _, l := range lines {
		m := parseLineT(t, l)
		if fmtAny(m["id"]) == "41" {
			seenRespA = true
		}
		if m["method"] == "session/update" {
			u := m["params"].(map[string]any)["update"].(map[string]any)
			txt := u["content"].(map[string]any)["text"].(string)
			texts = append(texts, txt)
			if strings.HasPrefix(txt, "B-") && !seenRespA {
				seenBBeforeResponseA = true
			}
		}
	}
	if seenBBeforeResponseA {
		t.Fatalf("B started before A settled: %v", texts)
	}
	if len(texts) != 4 {
		t.Fatalf("expected 4 deltas, got %v", texts)
	}
}

func parseLineT(t *testing.T, l string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(l), &m); err != nil {
		t.Fatalf("bad json line %q: %v", l, err)
	}
	return m
}

// The SDK surface routes typed operations through wfcontrol.Dispatch, the same
// entry point `wf op` uses.
func TestSDKControlSharesDispatch(t *testing.T) {
	sdk := wfacp.NewSDK(wfacp.New(nil))
	sdk.Control = func() *wfcontrol.ControlCtx {
		return &wfcontrol.ControlCtx{Surface: wfcontrol.SurfaceSDK}
	}
	in := strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"op/list"}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"op/call","params":{"op":"op.describe","args":{"op":"model.set"}}}` + "\n" +
			`{"jsonrpc":"2.0","id":3,"method":"op/call","params":{"op":"does.not.exist","args":{}}}` + "\n")
	var out bytes.Buffer
	if err := sdk.Serve(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d: %s", len(lines), out.String())
	}
	m0 := parseLineT(t, lines[0])
	if m0["result"] == nil {
		t.Fatalf("op/list result missing: %v", m0)
	}
	m2 := parseLineT(t, lines[2])
	if m2["error"] == nil || !strings.Contains(m2["error"].(map[string]any)["message"].(string), "WF8101") {
		t.Fatalf("expected WF8101 through SDK, got %v", m2)
	}
}

// BF-0501-FRONTEND: a prompter can ask the ACP client to approve an action via
// a session/approval notification and block until session/approval_resolve
// answers the ticket.
func TestApprovalRoundTrip(t *testing.T) {
	var srv *wfacp.Server
	answers := make(chan bool, 1)
	p := func(ctx context.Context, sid string, text string, emit func(wfcore.AgentEvent)) (wfcore.ExitKind, error) {
		srv.RequestApproval(sid, 7, "fs.write", "/tmp/x", func(allow bool) { answers <- allow })
		if <-answers {
			emit(wfcore.TextDelta{Text: "allowed"})
			return wfcore.ExitStop, nil
		}
		emit(wfcore.TextDelta{Text: "denied"})
		return wfcore.ExitStop, nil
	}
	st := startStream(t, p)
	srv = st.srv
	sid := st.newSession()
	st.send(promptReq(50, sid, "do it"))
	note := st.waitFor(func(m map[string]any) bool { return m["method"] == "session/approval" }, 2*time.Second)
	if note == nil {
		t.Fatalf("no session/approval notification: %v", st.all())
	}
	params := note["params"].(map[string]any)
	if params["sessionId"] != sid || params["kind"] != "fs.write" || params["target"] != "/tmp/x" || fmtAny(params["ticket"]) != "7" {
		t.Fatalf("approval params = %v", params)
	}
	st.send(`{"jsonrpc":"2.0","id":51,"method":"session/approval_resolve","params":{"ticket":7,"allow":true}}`)
	rr := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "51" }, 2*time.Second)
	if rr == nil || rr["result"].(map[string]any)["ok"] != true {
		t.Fatalf("resolve response = %v", rr)
	}
	pr := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "50" }, 2*time.Second)
	if pr == nil || pr["result"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatalf("prompt response = %v", pr)
	}
	// A second resolve for the same ticket is rejected: it is no longer open.
	st.send(`{"jsonrpc":"2.0","id":52,"method":"session/approval_resolve","params":{"ticket":7,"allow":false}}`)
	r2 := st.waitFor(func(m map[string]any) bool { return fmtAny(m["id"]) == "52" }, 2*time.Second)
	if r2 == nil || r2["error"] == nil {
		t.Fatalf("second resolve should fail, got %v", r2)
	}
	if m := st.waitFor(func(m map[string]any) bool {
		if m["method"] != "session/update" {
			return false
		}
		u, _ := m["params"].(map[string]any)["update"].(map[string]any)
		c, _ := u["content"].(map[string]any)
		return c["text"] == "allowed"
	}, 2*time.Second); m == nil {
		t.Fatalf("allowed text never streamed: %v", st.all())
	}
}
