package wfprovider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	_ "github.com/crayonlu/wonderful/internal/wfcredentials"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

type mapStore struct {
	m map[wfcore.CredentialRef]string
}

func (s mapStore) Resolve(_ context.Context, ref wfcore.CredentialRef) (*wfcore.SecretHandle, error) {
	v, ok := s.m[ref]
	if !ok {
		return nil, &wfcore.WFError{Code: wfcore.WF6300, Op: "credential_not_found", Msg: "missing"}
	}
	return wfcore.NewSecretHandle(ref, v), nil
}
func (mapStore) Refresh(context.Context) error { return nil }

func writeProviderConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProviderConfigLoadAndDump(t *testing.T) {
	p := writeProviderConfig(t, `
[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "qiniu/conatus-free"

[plugins.options.provider.goai.providers.qiniu]
kind = "openai"
base_url = "https://api.example.test/v1"
wire = "openai-completions"
model = "qiniu/conatus-free"
api_key = { credential = "qiniu/main" }
`)
	cfg, err := wfprovider.LoadProviderConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	spec := cfg.Providers["qiniu"]
	if spec.Credential != "qiniu/main" || spec.BaseURL != "https://api.example.test/v1" {
		t.Fatalf("bad spec: %+v", spec)
	}
	b, _ := json.Marshal(cfg.DumpRedacted())
	if strings.Contains(string(b), "sk-") || !strings.Contains(string(b), `"qiniu/main"`) {
		t.Fatalf("dump is not redacted/ref-only: %s", b)
	}
}

func TestLiteralSecretInConfigIsWF6303(t *testing.T) {
	p := writeProviderConfig(t, `
[plugins.options.provider.goai.providers.qiniu]
kind = "openai"
model = "qiniu/conatus-free"
api_key = "sk-literal-secret"
`)
	_, err := wfprovider.LoadProviderConfig(p)
	if wfcore.CodeOf(err) != wfcore.WF6303 {
		t.Fatalf("want WF6303, got %v", err)
	}
	if strings.Contains(err.Error(), "sk-literal-secret") {
		t.Fatalf("error leaked literal secret: %v", err)
	}
}

func TestConfigureResolvesCredentialAndSendsKey(t *testing.T) {
	var mu sync.Mutex
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = b
		mu.Lock()
		auth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseChat("pong", "stop", nil))
	}))
	defer srv.Close()
	cfg := &wfprovider.ProviderConfig{Providers: map[string]wfprovider.ProviderSpec{
		"qiniu": {Kind: "openai", BaseURL: srv.URL, Wire: message.WireOpenAIChatCompletions, Model: "qiniu/conatus-free", Credential: "qiniu/main"},
	}}
	store := mapStore{m: map[wfcore.CredentialRef]string{"qiniu/main": "sk-from-store"}}
	wfprovider.ResetModelsForTest()
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatal(err)
	}
	sys, proj := messageFixture(t)
	stream, err := providerStream().Stream(context.Background(), &wfcore.Request{
		Model: "qiniu/conatus-free", WireFormat: message.WireOpenAIChatCompletions,
		System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, ok, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	mu.Lock()
	got := auth
	mu.Unlock()
	if got != "Bearer sk-from-store" {
		t.Fatalf("Authorization = %q, want store key", got)
	}
}

func TestProviderInitUsesInjectedStore(t *testing.T) {
	// full graph: credentials.file provides CredentialStore; provider.goai gets it
	// from PluginCtx and builds its model from WF_CONFIG.
	var mu sync.Mutex
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseChat("ok", "stop", nil))
	}))
	defer srv.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	body := fmt.Sprintf(`[plugins.options.provider.goai]
[plugins.options.provider.goai.providers.qiniu]
kind = "openai"
base_url = %q
wire = "openai-completions"
model = "qiniu/conatus-free"
api_key = { credential = "qiniu/main" }
`, srv.URL)
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", cfgPath)
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(dir, "credentials.toml"))
	t.Setenv("WF_CREDENTIAL_QINIU_MAIN", "sk-injected")

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{"provider.goai", "credentials.file"}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	defer run.Shutdown()
	sys, proj := messageFixture(t)
	stream, err := providerStream().Stream(context.Background(), &wfcore.Request{
		Model: "qiniu/conatus-free", WireFormat: message.WireOpenAIChatCompletions,
		System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, ok, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	mu.Lock()
	got := auth
	mu.Unlock()
	if got != "Bearer sk-injected" {
		t.Fatalf("Authorization = %q", got)
	}
}
