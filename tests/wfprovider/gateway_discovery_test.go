package wfprovider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

type gatewayProbe struct {
	mu    sync.Mutex
	paths []string
	auths []string
}

func (p *gatewayProbe) snapshot() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.paths...), append([]string(nil), p.auths...)
}

// startModelsGateway serves OpenAI-style GET .../models with the given ids and
// status; every request path and Authorization header is recorded.
func startModelsGateway(t *testing.T, ids []string, status int) (*httptest.Server, *gatewayProbe) {
	t.Helper()
	probe := &gatewayProbe{}
	data := make([]map[string]string, 0, len(ids))
	for _, id := range ids {
		data = append(data, map[string]string{"id": id})
	}
	payload, err := json.Marshal(map[string]any{"object": "list", "data": data})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probe.mu.Lock()
		probe.paths = append(probe.paths, r.URL.Path)
		probe.auths = append(probe.auths, r.Header.Get("Authorization"))
		probe.mu.Unlock()
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(payload)
			return
		}
		http.Error(w, "unexpected request", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv, probe
}

func assertNoSecret(t *testing.T, cfg *wfprovider.ProviderConfig, secret string) {
	t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), secret) {
		t.Fatal("config leaked a plaintext secret")
	}
}

func configureEnv(t *testing.T, cfg *wfprovider.ProviderConfig, keyEnv, secret string) {
	t.Helper()
	store := mapStore{m: map[wfcore.CredentialRef]string{
		wfcore.CredentialRef("env:" + keyEnv): secret,
	}}
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatalf("Configure = %v", err)
	}
}

// TestDiscoverFromEnvRegistersWFModel gates AC-0861-1: WF_MODEL is registered
// on the discovered OpenAI-compatible provider, including gateway aliases that
// are absent from the remote catalogue.
func TestDiscoverFromEnvRegistersWFModel(t *testing.T) {
	const secret = "magpie-secret-key"
	t.Run("WF_MODEL from remote catalogue", func(t *testing.T) {
		srv, probe := startModelsGateway(t, []string{"auto/hy4.1-flash"}, http.StatusOK)
		env := map[string]string{
			"OPENAI_API_KEY":  secret,
			"OPENAI_BASE_URL": srv.URL + "/v1",
			"WF_MODEL":        "auto/hy4.1-flash",
		}
		cfg := wfprovider.DiscoverFromEnv(func(k string) string { return env[k] })
		if cfg == nil || cfg.DefaultModel != "auto/hy4.1-flash" {
			t.Fatalf("DefaultModel = %+v, want auto/hy4.1-flash", cfg)
		}
		if got := cfg.Providers["openai"].Model; got != "auto/hy4.1-flash" {
			t.Fatalf("openai spec.Model = %q, want auto/hy4.1-flash", got)
		}
		assertNoSecret(t, cfg, secret)
		configureEnv(t, cfg, "OPENAI_API_KEY", secret)
		if !registeredModel("auto/hy4.1-flash") {
			t.Fatal("WF_MODEL was not registered on the discovered provider")
		}
		if registeredModel("gpt-4o") {
			t.Fatal("stale gpt-4o should not be registered on the custom gateway")
		}
		paths, auths := probe.snapshot()
		if !reflect.DeepEqual(paths, []string{"/v1/models"}) {
			t.Fatalf("probe paths = %v, want [/v1/models]", paths)
		}
		if !reflect.DeepEqual(auths, []string{"Bearer " + secret}) {
			t.Fatalf("probe auth = %v, want Bearer <key>", auths)
		}
	})

	t.Run("WF_MODEL alias absent from remote catalogue", func(t *testing.T) {
		srv, _ := startModelsGateway(t, []string{"auto/hy4.1-flash"}, http.StatusOK)
		env := map[string]string{
			"OPENAI_API_KEY":  secret,
			"OPENAI_BASE_URL": srv.URL + "/v1",
			"WF_MODEL":        "gateway/custom-alias",
		}
		cfg := wfprovider.DiscoverFromEnv(func(k string) string { return env[k] })
		if cfg == nil || cfg.DefaultModel != "gateway/custom-alias" {
			t.Fatalf("DefaultModel = %+v", cfg)
		}
		configureEnv(t, cfg, "OPENAI_API_KEY", secret)
		if !registeredModel("gateway/custom-alias") || !registeredModel("auto/hy4.1-flash") {
			t.Fatal("WF_MODEL alias and remote ids must both be registered")
		}
	})
}

// TestCustomOpenAIBaseURLUsesRemoteModels gates AC-0861-2: zero-config custom
// gateways pick the first remote id when gpt-4o is unavailable, and a failed
// catalogue probe never blocks startup.
func TestCustomOpenAIBaseURLUsesRemoteModels(t *testing.T) {
	const secret = "magpie-secret-key"
	ids := []string{"auto/hy4.1-flash", "auto/other"}
	srv, probe := startModelsGateway(t, ids, http.StatusOK)
	env := map[string]string{
		"OPENAI_API_KEY":  secret,
		"OPENAI_BASE_URL": srv.URL + "/v1",
	}
	cfg := wfprovider.DiscoverFromEnv(func(k string) string { return env[k] })
	if cfg == nil {
		t.Fatal("expected discovered config")
	}
	if got := cfg.DefaultModel; got != "auto/hy4.1-flash" {
		t.Fatalf("DefaultModel = %q, want first remote id auto/hy4.1-flash", got)
	}
	if got := cfg.Providers["openai"].Model; got != "auto/hy4.1-flash" {
		t.Fatalf("openai spec.Model = %q, want auto/hy4.1-flash", got)
	}
	if !reflect.DeepEqual(cfg.ExtraModels["openai"], ids) {
		t.Fatalf("ExtraModels[openai] = %v, want %v", cfg.ExtraModels["openai"], ids)
	}
	assertNoSecret(t, cfg, secret)
	configureEnv(t, cfg, "OPENAI_API_KEY", secret)
	if !registeredModel("auto/hy4.1-flash") || !registeredModel("auto/other") {
		t.Fatal("remote ids were not registered")
	}
	if registeredModel("gpt-4o") {
		t.Fatal("gpt-4o should not be registered when the gateway lacks it")
	}
	paths, auths := probe.snapshot()
	if !reflect.DeepEqual(paths, []string{"/v1/models"}) {
		t.Fatalf("probe paths = %v, want [/v1/models]", paths)
	}
	if !reflect.DeepEqual(auths, []string{"Bearer " + secret}) {
		t.Fatalf("probe auth = %v, want Bearer <key>", auths)
	}

	t.Run("gpt-4o present keeps vendor default", func(t *testing.T) {
		withDefault, _ := startModelsGateway(t, []string{"auto/hy4.1-flash", "gpt-4o"}, http.StatusOK)
		e := map[string]string{"OPENAI_API_KEY": secret, "OPENAI_BASE_URL": withDefault.URL + "/v1"}
		got := wfprovider.DiscoverFromEnv(func(k string) string { return e[k] })
		if got == nil || got.DefaultModel != "gpt-4o" {
			t.Fatalf("DefaultModel = %+v, want gpt-4o", got)
		}
	})

	t.Run("probe failure is non-fatal", func(t *testing.T) {
		broken, _ := startModelsGateway(t, nil, http.StatusInternalServerError)
		e := map[string]string{"OPENAI_API_KEY": secret, "OPENAI_BASE_URL": broken.URL + "/v1"}
		got := wfprovider.DiscoverFromEnv(func(k string) string { return e[k] })
		if got == nil || got.DefaultModel != "gpt-4o" || got.Providers["openai"].Model != "gpt-4o" {
			t.Fatalf("probe failure changed zero-config defaults: %+v", got)
		}
		configureEnv(t, got, "OPENAI_API_KEY", secret)
		if !registeredModel("gpt-4o") {
			t.Fatal("gpt-4o should remain callable when probe fails")
		}
	})

	t.Run("modelsEndpoint avoids double suffix", func(t *testing.T) {
		got, err := wfprovider.DiscoverRemoteOpenAIModels(context.Background(), srv.URL+"/v1/models", secret)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, ids) {
			t.Fatalf("DiscoverRemoteOpenAIModels = %v, want %v", got, ids)
		}
	})
}

// TestAvailableModelsIncludesRemoteGatewayIDs gates the model.list catalogue
// half of AC-0861-2.
func TestAvailableModelsIncludesRemoteGatewayIDs(t *testing.T) {
	const secret = "magpie-secret-key"
	ids := []string{"auto/hy4.1-flash", "auto/other"}
	srv, _ := startModelsGateway(t, ids, http.StatusOK)
	env := map[string]string{
		"OPENAI_API_KEY":  secret,
		"OPENAI_BASE_URL": srv.URL + "/v1",
	}
	got := wfprovider.AvailableModels("", "", "", func(k string) string { return env[k] })
	want := []string{"auto/hy4.1-flash", "auto/other"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AvailableModels = %v, want %v", got, want)
	}
	for _, id := range got {
		if strings.Contains(id, secret) {
			t.Fatal("catalogue leaked a secret")
		}
	}

	env["WF_MODEL"] = "gateway/alias"
	got = wfprovider.AvailableModels("", "", "", func(k string) string { return env[k] })
	want = []string{"auto/hy4.1-flash", "auto/other", "gateway/alias"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AvailableModels with WF_MODEL = %v, want %v", got, want)
	}
}
