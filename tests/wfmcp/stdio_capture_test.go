package wfmcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfmcp"
	"github.com/crayonlu/wonderful/internal/wfwirecheck"
)

// stdioTeeJS spawns a real MCP server child, pipes stdin/stdout through
// itself and records raw bytes both ways to separate log files. This gives
// exact wire framing evidence without touching client code.
const stdioTeeJS = `
const fs = require('fs');
const { spawn } = require('child_process');
const [inLog, outLog, serverPath] = process.argv.slice(2);
const fi = fs.openSync(inLog, 'a');
const fo = fs.openSync(outLog, 'a');
const child = spawn('node', [serverPath], { stdio: ['pipe', 'pipe', 'inherit'] });
process.stdin.on('data', d => { fs.writeSync(fi, d); child.stdin.write(d); });
child.stdout.on('data', d => { fs.writeSync(fo, d); process.stdout.write(d); });
child.on('exit', (code, sig) => { process.exit(code ?? (sig ? 137 : 0)); });
process.on('SIGTERM', () => { child.kill('SIGKILL'); process.exit(0); });
`

func splitFrames(raw string) [][]byte {
	var out [][]byte
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(ln) != "" {
			out = append(out, []byte(ln))
		}
	}
	return out
}

func TestStdioWireCapturedFramingAndNotificationId(t *testing.T) {
	nodeAvailable(t)
	dir := t.TempDir()
	inLog := filepath.Join(dir, "client-to-server.ndjson")
	outLog := filepath.Join(dir, "server-to-client.ndjson")
	tee := writeMcpServer(t, stdioTeeJS)
	strict := filepath.Join(dir, "strict.cjs")
	// Reuse strictMcpJS source by writing it into a fresh path via helper logic.
	if err := os.WriteFile(strict, []byte(strictMcpJS), 0o600); err != nil {
		t.Fatal(err)
	}

	srv, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "tee", Kind: wfmcp.KindStdio, Command: "node",
		Args: []string{tee, inLog, outLog, strict},
	}, wfmcp.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := srv.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	id := echoToolID(t, srv)
	if _, err := srv.Call(ctx, id, json.RawMessage(`{"text":"wire"}`)); err != nil {
		t.Fatal(err)
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	// Give OS a moment to flush writes from the exited wrapper.
	time.Sleep(100 * time.Millisecond)

	inRaw, err := os.ReadFile(inLog)
	if err != nil {
		t.Fatal(err)
	}
	outRaw, err := os.ReadFile(outLog)
	if err != nil {
		t.Fatal(err)
	}
	inFrames := splitFrames(string(inRaw))
	outFrames := splitFrames(string(outRaw))
	if len(inFrames) < 4 || len(outFrames) < 3 {
		t.Fatalf("frames too few: in=%d out=%d", len(inFrames), len(outFrames))
	}
	for _, f := range inFrames {
		if iss := wfwirecheck.JSONRPCLineIssues(f); len(iss) != 0 {
			t.Fatalf("client frame invalid %v: %s", iss, f)
		}
	}
	for _, f := range outFrames {
		if iss := wfwirecheck.JSONRPCLineIssues(f); len(iss) != 0 {
			t.Fatalf("server frame invalid %v: %s", iss, f)
		}
	}

	var first, second map[string]any
	_ = json.Unmarshal(inFrames[0], &first)
	_ = json.Unmarshal(inFrames[1], &second)
	if first["method"] != "initialize" || first["id"] == nil {
		t.Fatalf("first frame not initialize with id: %v", first)
	}
	if second["method"] != "notifications/initialized" {
		t.Fatalf("second frame = %v", second)
	}
	if _, hasID := second["id"]; hasID {
		t.Fatalf("notifications/initialized carried an id: %s", inFrames[1])
	}

	if root := os.Getenv("WF_CAPTURE_DIR"); root != "" {
		sub := filepath.Join(root, "mcp-stdio")
		_ = os.MkdirAll(sub, 0o700)
		_ = os.WriteFile(filepath.Join(sub, "client-to-server.ndjson"), inRaw, 0o600)
		_ = os.WriteFile(filepath.Join(sub, "server-to-client.ndjson"), outRaw, 0o600)
	}
}

// Closing an MCP stdio server must terminate its process group, not just the
// direct child, so background grandchildren cannot leak.
func TestStdioCloseReapsProcessGroupGrandchildren(t *testing.T) {
	nodeAvailable(t)
	if testing.Short() {
		t.Skip("short")
	}
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	js := `
const { spawn } = require('child_process');
const fs = require('fs');
const child = spawn('sleep', ['30'], { stdio: 'ignore' });
fs.writeFileSync(process.env.GC_PID_FILE, String(child.pid));
process.stdin.resume();
`
	script := writeMcpServer(t, js)
	srv, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "pg", Kind: wfmcp.KindStdio, Command: "node", Args: []string{script},
		Env: []string{"GC_PID_FILE=" + pidFile},
	}, wfmcp.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The server never answers initialize — cancel triggers Close via life ctx.
	// Instead start and give it a moment to spawn its grandchild, then Close directly.
	_ = cancel
	// Connect would block until life ctx; run in goroutine or just wait for pid file:
	go func() { _, _ = srv.Connect(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	var gcPid string
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(pidFile); err == nil && len(b) > 0 {
			gcPid = strings.TrimSpace(string(b))
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if gcPid == "" {
		t.Fatal("grandchild pid not written")
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	// Allow reaping of group members.
	time.Sleep(200 * time.Millisecond)
	// A zombie in a closed group still has kill(pid, 0) succeed only while parent
	// has not reaped it; our shell/child is reparented to init and reaped quickly.
	var reaped bool
	for i := 0; i < 20; i++ {
		if err := syscall.Kill(mustAtoi(t, gcPid), 0); err != nil {
			reaped = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !reaped {
		t.Fatalf("grandchild pid %s still alive after server Close", gcPid)
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n := 0
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n <= 0 {
		t.Fatalf("bad pid %q", s)
	}
	return n
}
