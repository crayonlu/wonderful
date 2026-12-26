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
