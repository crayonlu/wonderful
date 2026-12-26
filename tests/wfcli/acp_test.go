package wfcli_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
)

// BF-0702-WFRUN: `wf acp` is the terminal entry point that connects the ACP
// server's Prompter to the real engine wiring (HeadlessRun), so an editor can
// dial it directly instead of only the fake provider the 0702 unit tests use.
func TestAcpCLIEndToEnd(t *testing.T) {
	prev := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = prev }()
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		if req.Sink != nil {
			_ = req.Sink.OnAgent(ctx, wfcore.TextDelta{Text: "hi " + req.Prompt})
		}
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop, Usage: wfheadless.Usage{}}, nil
	}

	pr, pw := io.Pipe()
	var out bytes.Buffer
	var outMu sync.Mutex
	syncOut := &syncWriter{w: &out, mu: &outMu}

	prevStdin := wfcli.Stdin
	wfcli.Stdin = pr
	defer func() { wfcli.Stdin = prevStdin }()

	done := make(chan int, 1)
	go func() {
		var errb bytes.Buffer
		done <- wfcli.Run([]string{"acp"}, syncOut, &errb)
	}()

	send := func(line string) { _, _ = pw.Write([]byte(line + "\n")) }
	waitFor := func(id string, timeout time.Duration) map[string]any {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			outMu.Lock()
			snapshot := out.String()
			outMu.Unlock()
			sc := bufio.NewScanner(strings.NewReader(snapshot))
			for sc.Scan() {
				var m map[string]any
				if json.Unmarshal(sc.Bytes(), &m) != nil {
					continue
				}
				if idv, ok := m["id"]; ok && fmtID(idv) == id {
					return m
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if m := waitFor("1", 2*time.Second); m == nil {
		t.Fatalf("no initialize response, out=%s", out.String())
	}
	send(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{}}`)
	m := waitFor("2", 2*time.Second)
	if m == nil {
		t.Fatalf("no session/new response, out=%s", out.String())
	}
	res, _ := m["result"].(map[string]any)
	sid, _ := res["sessionId"].(string)
	if sid == "" {
		t.Fatalf("no sessionId in %v", m)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"` + sid + `","prompt":[{"type":"text","text":"world"}]}}`)
	pm := waitFor("3", 2*time.Second)
	if pm == nil {
		t.Fatalf("no prompt response, out=%s", out.String())
	}
	pres, _ := pm["result"].(map[string]any)
	if pres["stopReason"] != "end_turn" {
		t.Fatalf("stopReason = %v (full=%v)", pres["stopReason"], pm)
	}

	_ = pw.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("wf acp exit = %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wf acp did not exit after stdin closed")
	}

	outMu.Lock()
	final := out.String()
	outMu.Unlock()
	if !strings.Contains(final, "session/update") {
		t.Fatalf("no session/update notification seen, out=%s", final)
	}
}

// BF-0501-FRONTEND: `wf acp` forwards approval tickets to the client as
// session/approval notifications and unblocks the engine when the client
// answers with session/approval_resolve.
func TestAcpCLIApprovalRoundTrip(t *testing.T) {
	prev := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = prev }()
	answers := make(chan bool, 1)
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		if req.ApprovalSink == nil {
			return wfcli.HeadlessResponse{}, io.ErrUnexpectedEOF
		}
		req.ApprovalSink(7, "fs_write", "/tmp/x", func(allow bool) { answers <- allow })
		select {
		case allow := <-answers:
			if req.Sink != nil {
				text := "denied"
				if allow {
					text = "allowed"
				}
				_ = req.Sink.OnAgent(ctx, wfcore.TextDelta{Text: text})
			}
			return wfcli.HeadlessResponse{Exit: wfcore.ExitStop}, nil
		case <-ctx.Done():
			return wfcli.HeadlessResponse{}, ctx.Err()
		}
	}

	pr, pw := io.Pipe()
	var out bytes.Buffer
	var outMu sync.Mutex
	syncOut := &syncWriter{w: &out, mu: &outMu}
	prevStdin := wfcli.Stdin
	wfcli.Stdin = pr
	defer func() { wfcli.Stdin = prevStdin }()
	done := make(chan int, 1)
	go func() {
		var errb bytes.Buffer
		done <- wfcli.Run([]string{"acp"}, syncOut, &errb)
	}()
	send := func(line string) { _, _ = pw.Write([]byte(line + "\n")) }
	waitMatch := func(pred func(map[string]any) bool, timeout time.Duration) map[string]any {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			outMu.Lock()
			snapshot := out.String()
			outMu.Unlock()
			sc := bufio.NewScanner(strings.NewReader(snapshot))
			for sc.Scan() {
				var m map[string]any
				if json.Unmarshal(sc.Bytes(), &m) != nil {
					continue
				}
				if pred(m) {
					return m
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if waitMatch(func(m map[string]any) bool { return fmtID(m["id"]) == "1" }, 2*time.Second) == nil {
		t.Fatal("no initialize response")
	}
	send(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{}}`)
	m := waitMatch(func(m map[string]any) bool { return fmtID(m["id"]) == "2" }, 2*time.Second)
	if m == nil {
		t.Fatal("no session/new response")
	}
	sid := m["result"].(map[string]any)["sessionId"].(string)
	send(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"` + sid + `","prompt":[{"type":"text","text":"go"}]}}`)
	note := waitMatch(func(m map[string]any) bool { return m["method"] == "session/approval" }, 2*time.Second)
	if note == nil {
		t.Fatalf("no session/approval notification, out=%s", out.String())
	}
	params := note["params"].(map[string]any)
	if params["sessionId"] != sid || params["kind"] != "fs_write" || params["target"] != "/tmp/x" || fmtID(params["ticket"]) != "7" {
		t.Fatalf("approval params = %v", params)
	}
	send(`{"jsonrpc":"2.0","id":4,"method":"session/approval_resolve","params":{"ticket":7,"allow":true}}`)
	rr := waitMatch(func(m map[string]any) bool { return fmtID(m["id"]) == "4" }, 2*time.Second)
	if rr == nil || rr["result"].(map[string]any)["ok"] != true {
		t.Fatalf("resolve response = %v", rr)
	}
	pm := waitMatch(func(m map[string]any) bool { return fmtID(m["id"]) == "3" }, 2*time.Second)
	if pm == nil || pm["result"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatalf("prompt response = %v", pm)
	}
	outMu.Lock()
	final := out.String()
	outMu.Unlock()
	if !strings.Contains(final, `"allowed"`) {
		t.Fatalf("engine did not receive allow=true, out=%s", final)
	}
	_ = pw.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("wf acp exit = %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wf acp did not exit after stdin closed")
	}
}

func fmtID(v any) string {
	switch x := v.(type) {
	case float64:
		if x == float64(int64(x)) {
			return strings_itoa(int64(x))
		}
	case string:
		return x
	}
	return ""
}

func strings_itoa(n int64) string {
	return (func() string {
		if n == 0 {
			return "0"
		}
		neg := n < 0
		if neg {
			n = -n
		}
		var b []byte
		for n > 0 {
			b = append([]byte{byte('0' + n%10)}, b...)
			n /= 10
		}
		if neg {
			return "-" + string(b)
		}
		return string(b)
	})()
}

type syncWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
