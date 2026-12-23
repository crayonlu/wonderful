package wfmcp_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
	"github.com/crayonlu/wonderful/internal/wfoutput"
	"github.com/crayonlu/wonderful/internal/wfredact"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// fakeServer builds the testdata MCP server once per call site.
func fakeServer(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "mcpserver")
	cmd := exec.Command("go", "build", "-o", out, "../../tests/testdata/mcpserver")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build mcpserver: %v\n%s", err, b)
	}
	return out
}

func shortConfig() wfmcp.Config {
	cfg := wfmcp.DefaultConfig()
	cfg.ReconnectInitial = 5 * time.Millisecond
	cfg.ReconnectMax = 20 * time.Millisecond
	cfg.ReconnectRetries = 1
	return cfg
}

// AC-02: a real stdio server negotiates, lists and executes a tool.
func TestE2EStdioServerToolCall(t *testing.T) {
	bin := fakeServer(t)
	srv, err := wfmcp.NewServer(wfmcp.Spec{Name: "fake", Kind: wfmcp.KindStdio, Command: bin}, shortConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	h, err := srv.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if h.ServerName != "fake" || h.ProtocolVersion != "2024-11-05" {
		t.Fatalf("handshake = %+v", h)
	}
	tools, err := srv.ListTools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "mcp__fake__echo" {
		t.Fatalf("tools = %+v", tools)
	}
	res, err := srv.Call(ctx, tools[0].ID, json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Content) != "echo:hi" {
		t.Fatalf("content = %q", res.Content)
	}
}

// AC-03: a server that dies on every call exhausts the reconnect budget.
func TestServerKillBackoffWF6604(t *testing.T) {
	bin := fakeServer(t)
	srv, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "fake", Kind: wfmcp.KindStdio, Command: bin,
		Env: []string{"MCP_FAKE_MODE=die"},
	}, shortConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := srv.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	tools, err := srv.ListTools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = srv.Call(ctx, tools[0].ID, json.RawMessage(`{"text":"x"}`))
	if wfcore.CodeOf(err) != wfcore.WF6604 {
		t.Fatalf("error = %v, want WF6604", err)
	}
}

// AC-03: an oversized frame is WF6603 and is not retried.
func TestTruncatedNDJSONWF6603(t *testing.T) {
	bin := fakeServer(t)
	spec := wfmcp.Spec{
		Name: "garbage", Kind: wfmcp.KindStdio, Command: bin,
		Env: []string{"MCP_FAKE_MODE=garbage"}, MaxFrameBytes: 512,
	}
	srv, err := wfmcp.NewServer(spec, shortConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err = srv.Connect(ctx)
	if wfcore.CodeOf(err) != wfcore.WF6603 {
		t.Fatalf("error = %v, want WF6603", err)
	}
}

// AC-04: MCP results pass the registry choke point: redacted first, then shaped
// and spilled, so neither the model nor the spill file sees the secret.
func TestScripted24kbSpillAndRecall(t *testing.T) {
	bin := fakeServer(t)
	var note string
	pool, err := wfmcp.NewPool(wfmcp.PoolConfig{
		Servers: []wfmcp.ServerSpec{{Name: "fake", Command: bin}},
	}, func(ev wfcore.CapabilityEvent) {
		if f, ok := ev.(wfcore.McpServerFailed); ok {
			note = f.Reason
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tools := pool.Tools()
	if len(tools) != 1 {
		t.Fatalf("tools = %d note=%s", len(tools), note)
	}

	reg := wftool.New(wftool.Options{})
	spillDir := t.TempDir()
	shaperCfg, err := wfoutput.LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	shaperCfg.SpillDir = spillDir
	shaperCfg.MaxInlineBytes = 24 << 10
	reg.SetShaper(wfoutput.NewService(shaperCfg).ShapeResult)
	red := wfredact.New(true, nil)
	secret := "sk-ant-abcdefghijklmnopqrstuvwx0123"
	red.RegisterSecret(secret, "credential:test/main")
	reg.SetRedactor(red.Redact)
	if err := reg.Register(tools[0].Name, wfmcp.NewTool(pool, tools[0])); err != nil {
		t.Fatal(err)
	}
	payload := secret + "\n" + strings.Repeat("z", 40<<10)
	args, _ := json.Marshal(map[string]string{"text": payload})
	results, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: tools[0].Name, Args: args},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].IsError {
		t.Fatalf("result = %+v", results)
	}
	if strings.Contains(results[0].Content, secret) {
		t.Fatal("model text leaked the secret")
	}
	if !strings.Contains(results[0].Content, "[REDACTED:") {
		t.Fatalf("no redaction placeholder in model text: %q", results[0].Content)
	}
	if !strings.Contains(results[0].Content, "recall") {
		t.Fatalf("oversized output was not shaped: %q", firstLine(results[0].Content))
	}
	var files int
	err = filepath.Walk(spillDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("spill %s leaked the secret", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("nothing was spilled")
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// AC-02: the http transport speaks JSON-RPC over POST and handles a session id.
func TestE2EHttpServerToolCall(t *testing.T) {
	srv := newHTTPFake(toolsPayload("echo"))
	defer srv.Close()
	server, err := wfmcp.NewServer(wfmcp.Spec{Name: "remote", Kind: wfmcp.KindHttp, URL: srv.URL()}, shortConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if _, err := server.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	tools, err := server.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "mcp__remote__echo" {
		t.Fatalf("tools = %+v last=%s resp=%s", tools, srv.last, srv.resp)
	}
	res, err := server.Call(context.Background(), tools[0].ID, json.RawMessage(`{"text":"hey"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "echo:hey") {
		t.Fatalf("content = %q", res.Content)
	}
	if n := srv.sessions(); n == 0 {
		t.Fatal("the client did not keep the Mcp-Session-Id header")
	}
}
