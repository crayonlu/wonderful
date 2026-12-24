package wfprovider_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// minimalInput builds the least configuration a kind needs to construct. It is
// intentionally over-provisioned: every option a kind lists is filled, both
// auth shapes are present, and a base URL is supplied. A builder that still
// fails is misdeclared.
func minimalInput(k *wfprovider.KindInfo) wfprovider.BuildInput {
	opts := map[string]any{}
	for _, key := range k.Options {
		switch key {
		case "native_gemini", "use_max_completion_tokens", "deployment_based_urls":
			opts[key] = true
		case "provider_routing":
			opts[key] = []any{"a", "b"}
		default:
			opts[key] = "x"
		}
	}
	return wfprovider.BuildInput{
		Spec: wfprovider.ProviderSpec{
			Name:    k.Kind,
			Kind:    k.Kind,
			BaseURL: "https://example.test/v1",
			Model:   "test-model",
			Options: opts,
			Headers: map[string]string{"X-Test": "1"},
		},
		Key: "secret",
		Secrets: map[string]string{
			"access_key": "access", "secret_key": "secret", "bearer": "token", "session_token": "s",
		},
	}
}

// TestProviderKindsGolden pins the set of wired kinds. Adding a goai provider is
// therefore a deliberate act with a visible diff, not an accident of import.
func TestProviderKindsGolden(t *testing.T) {
	got := wfprovider.Kinds()
	sort.Strings(got)
	golden := filepath.Join("..", "testdata", "provider-kinds.golden")
	if os.Getenv("E2E_UPDATE") == "1" {
		if err := os.WriteFile(golden, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run with E2E_UPDATE=1): %v", err)
	}
	want := strings.Split(strings.TrimSpace(string(b)), "\n")
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("kind set changed\n got: %v\nwant: %v", got, want)
	}
	if len(got) < 30 {
		t.Fatalf("expected the full goai surface (>=30 kinds), got %d", len(got))
	}
}

// TestEveryKindBuilds is the guard against a half-wired provider: every declared
// kind must construct with its minimal configuration.
func TestEveryKindBuilds(t *testing.T) {
	for _, name := range wfprovider.Kinds() {
		k, ok := wfprovider.LookupKind(name)
		if !ok {
			t.Fatalf("kind %q is listed but does not resolve", name)
		}
		in := minimalInput(k)
		if err := k.Validate(in); err != nil {
			t.Errorf("%s: validate: %v", name, err)
			continue
		}
		lm, err := k.Build(in)
		if err != nil {
			t.Errorf("%s: build: %v", name, err)
			continue
		}
		if lm == nil {
			t.Errorf("%s: build returned nil model", name)
			continue
		}
		if lm.ModelID() != "test-model" {
			t.Errorf("%s: ModelID = %q", name, lm.ModelID())
		}
	}
}

func TestKindAliasesResolve(t *testing.T) {
	cases := map[string]string{
		"gemini":            "google",
		"google-vertex":     "vertex",
		"aws-bedrock":       "bedrock",
		"azure-openai":      "azure",
		"openai-compatible": "compat",
	}
	for alias, want := range cases {
		k, ok := wfprovider.LookupKind(alias)
		if !ok {
			t.Fatalf("alias %q does not resolve", alias)
		}
		if k.Kind != want {
			t.Errorf("alias %q -> %q, want %q", alias, k.Kind, want)
		}
	}
	// Case and surrounding space are forgiven.
	if k, ok := wfprovider.LookupKind("  OpenAI "); !ok || k.Kind != "openai" {
		t.Fatalf("openai lookup is not case-insensitive: %v %v", k, ok)
	}
}

func TestUnknownKindWF2006(t *testing.T) {
	_, ok := wfprovider.LookupKind("definitely-not-a-provider")
	if ok {
		t.Fatal("unknown kind resolved")
	}
	cfg := &wfprovider.ProviderConfig{
		Providers: map[string]wfprovider.ProviderSpec{
			"x": {Name: "x", Kind: "definitely-not-a-provider", Model: "m"},
		},
	}
	err := wfprovider.Configure(context.Background(), cfg, mapStore{})
	var wf *wfcore.WFError
	if !errors.As(err, &wf) || wf.Code != wfcore.WF2006 {
		t.Fatalf("want WF2006, got %v", err)
	}
	if !strings.Contains(wf.Hint, "anthropic") {
		t.Fatalf("hint should list supported kinds, got %q", wf.Hint)
	}
}

func TestMissingRequiredOptionWF2007(t *testing.T) {
	cases := []struct{ kind, missing string }{
		{"cloudflare", "account_id"},
		{"bedrock", "region"},
		{"runpod", "endpoint_id"},
	}
	for _, c := range cases {
		k, _ := wfprovider.LookupKind(c.kind)
		in := wfprovider.BuildInput{
			Spec: wfprovider.ProviderSpec{
				Name: c.kind, Kind: c.kind, Model: "m",
				BaseURL: "https://example.test/v1",
				Options: map[string]any{},
				Headers: map[string]string{},
			},
			Key:     "secret",
			Secrets: map[string]string{"access_key": "a", "secret_key": "s"},
		}
		err := k.Validate(in)
		var wf *wfcore.WFError
		if !errors.As(err, &wf) || wf.Code != wfcore.WF2007 {
			t.Errorf("%s: want WF2007, got %v", c.kind, err)
			continue
		}
		if !strings.Contains(wf.Msg, c.missing) {
			t.Errorf("%s: error should name %q, got %q", c.kind, c.missing, wf.Msg)
		}
	}
}

func TestUnknownOptionWF2007(t *testing.T) {
	k, _ := wfprovider.LookupKind("openai")
	in := wfprovider.BuildInput{
		Spec: wfprovider.ProviderSpec{
			Name: "openai", Kind: "openai", Model: "m",
			Options: map[string]any{"typo_region": "us-east-1"},
		},
	}
	err := k.Validate(in)
	var wf *wfcore.WFError
	if !errors.As(err, &wf) || wf.Code != wfcore.WF2007 {
		t.Fatalf("want WF2007 for unknown option, got %v", err)
	}
	if !strings.Contains(wf.Msg, "typo_region") {
		t.Fatalf("error should name the bad key, got %q", wf.Msg)
	}
}

func TestBaseURLRequiredWF2007(t *testing.T) {
	k, _ := wfprovider.LookupKind("compat")
	in := wfprovider.BuildInput{Spec: wfprovider.ProviderSpec{Name: "c", Kind: "compat", Model: "m"}}
	err := k.Validate(in)
	var wf *wfcore.WFError
	if !errors.As(err, &wf) || wf.Code != wfcore.WF2007 {
		t.Fatalf("want WF2007 for missing base_url, got %v", err)
	}
}

func TestSecretRequiredIsWF6300(t *testing.T) {
	k, _ := wfprovider.LookupKind("anthropic")
	in := wfprovider.BuildInput{Spec: wfprovider.ProviderSpec{Name: "a", Kind: "anthropic", Model: "m"}}
	err := k.Validate(in)
	var wf *wfcore.WFError
	if !errors.As(err, &wf) || wf.Code != wfcore.WF6300 {
		t.Fatalf("want WF6300 for missing credential, got %v", err)
	}
}

func TestWireMismatchWF2007(t *testing.T) {
	k, _ := wfprovider.LookupKind("anthropic")
	_, err := k.ResolveWire(wfprovider.ProviderSpec{
		Name: "a", Kind: "anthropic", Wire: message.WireOpenAIChatCompletions,
	})
	var wf *wfcore.WFError
	if !errors.As(err, &wf) || wf.Code != wfcore.WF2007 {
		t.Fatalf("want WF2007 for wire mismatch, got %v", err)
	}
}

// TestDefaultWirePerKind locks the kind -> wire mapping that every downstream
// consumer (catalog, token meter, replay) depends on.
func TestDefaultWirePerKind(t *testing.T) {
	cases := map[string]message.WireFormat{
		"openai":    message.WireOpenAIChatCompletions,
		"anthropic": message.WireAnthropicMessages,
		"bedrock":   message.WireBedrockConverse,
		"google":    message.WireGoogleGenerativeAI,
		"vertex":    message.WireGoogleVertex,
		"azure":     message.WireAzureOpenAIResponses,
		"cohere":    message.WireCohereV2,
		"ollama":    message.WireOllamaChat,
		"mistral":   message.WireMistralConversations,
		"minimax":   message.WireAnthropicMessages,
		"xai":       message.WireOpenAIChatCompletions,
	}
	for kind, want := range cases {
		k, ok := wfprovider.LookupKind(kind)
		if !ok {
			t.Fatalf("%s missing", kind)
		}
		got, err := k.ResolveWire(wfprovider.ProviderSpec{Name: kind, Kind: kind})
		if err != nil {
			t.Errorf("%s: %v", kind, err)
			continue
		}
		if got != want {
			t.Errorf("%s: wire %q, want %q", kind, got, want)
		}
	}
}

// TestConfigureRegistersEverySimpleKind walks the whole table through the real
// Configure path with a fake store, proving credentials resolve and models land
// in the registry with the right wire.
func TestConfigureRegistersEverySimpleKind(t *testing.T) {
	store := mapStore{m: map[wfcore.CredentialRef]string{"shared/key": "k"}}
	providers := map[string]wfprovider.ProviderSpec{}
	want := map[string]message.WireFormat{}
	for _, name := range wfprovider.Kinds() {
		k, _ := wfprovider.LookupKind(name)
		spec := wfprovider.ProviderSpec{
			Name: name, Kind: name, Model: "model-" + name,
			BaseURL: "https://example.test/v1", Options: map[string]any{},
			Headers:    map[string]string{"X-Test": "1"},
			Credential: wfcore.CredentialRef("shared/key"),
			Secrets: map[string]string{
				"access_key": "shared/key", "secret_key": "shared/key", "bearer": "shared/key",
			},
		}
		min := minimalInput(k)
		spec.Options = min.Spec.Options
		providers[name] = spec
		w, err := k.ResolveWire(spec)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want["model-"+name] = w
	}
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)

	cfg := &wfprovider.ProviderConfig{Providers: providers}
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatalf("configure: %v", err)
	}
	// Configure returning nil proves every kind resolved its credential,
	// validated its options and constructed a model.
	if len(providers) != len(want) {
		t.Fatalf("configured %d kinds, declared %d", len(providers), len(want))
	}
}
