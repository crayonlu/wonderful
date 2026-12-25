package wfmcp_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// A stdio MCP server that dies on startup must surface its own stderr in the
// error instead of discarding the diagnostics.
func TestStdioFailureCarriesServerStderr(t *testing.T) {
	nodeAvailable(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "dies.cjs")
	body := `
process.stderr.write("boom: missing config at /etc/thing.json\n");
process.stderr.write("hint: run init first\n");
process.exit(3);
`
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "dies", Kind: wfmcp.KindStdio, Command: "node", Args: []string{script},
	}, func() wfmcp.Config {
		cfg := wfmcp.DefaultConfig()
		cfg.ReconnectInitial = 5 * time.Millisecond
		cfg.ReconnectMax = 10 * time.Millisecond
		cfg.ReconnectRetries = 1
		return cfg
	}())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = srv.Connect(ctx)
	if err == nil {
		t.Fatal("expected connect failure for a server that exits immediately")
	}
	msg := err.Error()
	if !strings.Contains(msg, "boom: missing config") {
		t.Fatalf("stderr diagnostics missing from error: %v", err)
	}
}
