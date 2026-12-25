package wfmcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// headerSink records the headers an MCP HTTP server saw, per request.
type headerSink struct {
	mu      sync.Mutex
	records []map[string]string
}

func (s *headerSink) record(h http.Header) {
	m := map[string]string{
		"Authorization": h.Get("Authorization"),
		"Tenant":        h.Get("X-Tenant"),
		"Scope":         h.Get("X-Scope"),
		"Trace":         h.Get("X-Trace"),
	}
	s.mu.Lock()
	s.records = append(s.records, m)
	s.mu.Unlock()
}

func (s *headerSink) last() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) == 0 {
		return nil
	}
	return s.records[len(s.records)-1]
}

func (s *headerSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

// newSinkServer answers initialize and tools/list while capturing headers.
func newSinkServer(t *testing.T, sink *headerSink) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     *int64 `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		sink.record(r.Header)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + fmt.Sprint(*req.ID) + `,"result":` + initOK + `}`))
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + fmt.Sprint(*req.ID) + `,"result":` + string(toolsPayload("echo")) + `}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
}

func connectList(t *testing.T, spec wfmcp.Spec) {
	t.Helper()
	server, err := wfmcp.NewServer(spec, shortConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if _, err := server.Connect(context.Background()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := server.ListTools(context.Background()); err != nil {
		t.Fatalf("list: %v", err)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// header_env lets a server take its token from an environment variable, so the
// secret is never written into config.
func TestHeaderEnvReachesServer(t *testing.T) {
	t.Setenv("MCP_TEST_TOKEN", "env-secret")
	sink := &headerSink{}
	srv := newSinkServer(t, sink)
	defer srv.Close()

	connectList(t, wfmcp.Spec{
		Name: "h", Kind: wfmcp.KindHttp, URL: srv.URL,
		HeaderEnv: map[string]string{"Authorization": "MCP_TEST_TOKEN"},
	})
	if got := sink.last(); got["Authorization"] != "env-secret" {
		t.Fatalf("header env not sent: %#v", got)
	}
}

// A rotated variable is picked up without rewriting config, because the value
// is read per request rather than cached at load time.
func TestHeaderEnvRotatesPerRequest(t *testing.T) {
	t.Setenv("MCP_TEST_TOKEN", "first")
	sink := &headerSink{}
	srv := newSinkServer(t, sink)
	defer srv.Close()

	spec := wfmcp.Spec{
		Name: "rot", Kind: wfmcp.KindHttp, URL: srv.URL,
		HeaderEnv: map[string]string{"Authorization": "MCP_TEST_TOKEN"},
	}
	connectList(t, spec)
	t.Setenv("MCP_TEST_TOKEN", "second")
	connectList(t, spec)

	// Connect also lists tools to fill Handshake, so one run makes three calls;
	// two runs with a rotated variable must show both values.
	if sink.count() < 4 {
		t.Fatalf("requests = %d, want at least 4", sink.count())
	}
	seen := map[string]bool{}
	for _, r := range sink.records {
		seen[r["Authorization"]] = true
	}
	if !seen["first"] || !seen["second"] {
		t.Fatalf("rotation not observed: %#v", seen)
	}
}

// A missing variable is an explicit WF6600 naming the variable, not a silently
// empty Authorization header.
func TestHeaderEnvUnsetIsWF6600(t *testing.T) {
	sink := &headerSink{}
	srv := newSinkServer(t, sink)
	defer srv.Close()
	server, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "missing", Kind: wfmcp.KindHttp, URL: srv.URL,
		HeaderEnv: map[string]string{"Authorization": "MCP_TEST_UNSET_TOKEN"},
	}, shortConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	_, err = server.Connect(context.Background())
	if err == nil || wfcore.CodeOf(err) != wfcore.WF6600 {
		t.Fatalf("want WF6600 for an unset header env, got %v", err)
	}
}

// Static headers carry non-secret values (tenant, trace id) alongside auth.
func TestStaticHeadersReachServer(t *testing.T) {
	t.Setenv("MCP_TEST_TOKEN", "k")
	sink := &headerSink{}
	srv := newSinkServer(t, sink)
	defer srv.Close()

	connectList(t, wfmcp.Spec{
		Name: "static", Kind: wfmcp.KindHttp, URL: srv.URL,
		Headers:   map[string]string{"X-Tenant": "acme", "X-Scope": "read", "X-Trace": "t1"},
		HeaderEnv: map[string]string{"Authorization": "MCP_TEST_TOKEN"},
	})
	got := sink.last()
	if got["Tenant"] != "acme" || got["Scope"] != "read" || got["Trace"] != "t1" {
		t.Fatalf("static headers missing: %#v", got)
	}
}

// Config parsing accepts a subtable of literal headers and one of header names
// backed by environment variables.
func TestServerSpecParsesHeaders(t *testing.T) {
	path := writeConfig(t, `
[[mcp.servers]]
name = "s"
url = "https://mcp.example.test/mcp"
headers = { "X-Tenant" = "acme" }
header_env = { "Authorization" = "MY_MCP_TOKEN" }
`)
	cfg, err := wfmcp.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Servers) != 1 {
		t.Fatalf("servers = %d", len(cfg.Servers))
	}
	s := cfg.Servers[0]
	if s.Headers["X-Tenant"] != "acme" {
		t.Fatalf("headers = %#v", s.Headers)
	}
	if s.HeaderEnv["Authorization"] != "MY_MCP_TOKEN" {
		t.Fatalf("header_env = %#v", s.HeaderEnv)
	}
	spec, err := s.Spec()
	if err != nil {
		t.Fatal(err)
	}
	if spec.Headers["X-Tenant"] != "acme" || spec.HeaderEnv["Authorization"] != "MY_MCP_TOKEN" {
		t.Fatalf("spec = %#v", spec)
	}
}

// A non-string header value is dropped: secrets never come through a literal.
func TestServerSpecRejectsNonStringHeader(t *testing.T) {
	path := writeConfig(t, `
[[mcp.servers]]
name = "bad"
url = "https://mcp.example.test/mcp"
headers = { "X-Token" = 42 }
`)
	cfg, err := wfmcp.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Servers[0].Headers) != 0 {
		t.Fatalf("non-string header value was kept: %#v", cfg.Servers[0].Headers)
	}
}
