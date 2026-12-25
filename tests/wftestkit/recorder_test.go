package wftestkit_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func TestRecordingProxyStreamsAndStrictRejects(t *testing.T) {
	up := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("proxied-pong", "stop", nil)))
	p := wftestkit.StartRecordingProxy(t, up.BaseURL(), true)

	// Invalid request (unpaired tool call) refused locally by strict proxy, upstream untouched.
	bad := `{"model":"m","messages":[{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]}]}`
	resp, err := http.Post(p.BaseURL()+"/v1/chat/completions", "application/json", bytes.NewBufferString(bad))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || up.Hits() != 0 {
		t.Fatalf("strict proxy status=%d upstream hits=%d", resp.StatusCode, up.Hits())
	}

	good := `{"model":"m","stream":true,"messages":[{"role":"user","content":"ping"}],"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}]}`
	resp, err = http.Post(p.BaseURL()+"/v1/chat/completions", "application/json", bytes.NewBufferString(good))
	if err != nil {
		t.Fatal(err)
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(buf.Bytes(), []byte("proxied-pong")) {
		t.Fatalf("proxied SSE not delivered: %d %s", resp.StatusCode, buf.String())
	}

	dir := t.TempDir()
	wftestkit.PersistCaptures(p, dir, "proxy-smoke")
	mf, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m []map[string]any
	if err := json.Unmarshal(mf, &m); err != nil || len(m) != 2 {
		t.Fatalf("manifest bad: %v %s", err, mf)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "req-002.resp.txt")); err != nil || !bytes.Contains(b, []byte("proxied-pong")) {
		t.Fatalf("raw response file missing: %v", err)
	}
}
