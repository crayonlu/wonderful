package wfprovider

// Provider kinds.
//
// goai ships a native adapter for every major wire family. Before this file
// existed the plugin only wired two of them (openai, anthropic) and rejected
// every other kind with WF2006, so a Google/Bedrock/xAI/Groq user had to fake
// an OpenAI-compatible endpoint. The table below makes the whole goai surface
// reachable from config, with an explicit contract per kind: which wire it
// speaks, which non-secret options it accepts, and what it requires.
//
// Anything not listed here is a genuine configuration error (WF2006). Option
// keys are validated, so a typo is WF2007 instead of a silent no-op.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/anthropic"
	"github.com/zendev-sh/goai/provider/azure"
	"github.com/zendev-sh/goai/provider/bedrock"
	"github.com/zendev-sh/goai/provider/cerebras"
	"github.com/zendev-sh/goai/provider/cheaperinference"
	"github.com/zendev-sh/goai/provider/cloudflare"
	"github.com/zendev-sh/goai/provider/cohere"
	"github.com/zendev-sh/goai/provider/compat"
	"github.com/zendev-sh/goai/provider/deepinfra"
	"github.com/zendev-sh/goai/provider/deepseek"
	"github.com/zendev-sh/goai/provider/fireworks"
	"github.com/zendev-sh/goai/provider/fptcloud"
	"github.com/zendev-sh/goai/provider/google"
	"github.com/zendev-sh/goai/provider/googleinteractions"
	"github.com/zendev-sh/goai/provider/groq"
	"github.com/zendev-sh/goai/provider/heabsy"
	"github.com/zendev-sh/goai/provider/llamacpp"
	"github.com/zendev-sh/goai/provider/minimax"
	"github.com/zendev-sh/goai/provider/mistral"
	"github.com/zendev-sh/goai/provider/nvidia"
	"github.com/zendev-sh/goai/provider/ollama"
	"github.com/zendev-sh/goai/provider/openai"
	"github.com/zendev-sh/goai/provider/openrouter"
	"github.com/zendev-sh/goai/provider/opper"
	"github.com/zendev-sh/goai/provider/perplexity"
	"github.com/zendev-sh/goai/provider/pi"
	"github.com/zendev-sh/goai/provider/requesty"
	"github.com/zendev-sh/goai/provider/runcrate"
	"github.com/zendev-sh/goai/provider/runpod"
	"github.com/zendev-sh/goai/provider/together"
	"github.com/zendev-sh/goai/provider/vertex"
	"github.com/zendev-sh/goai/provider/vllm"
	"github.com/zendev-sh/goai/provider/xai"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// BuildInput is everything a kind builder may use. Secret bytes live only here
// and are never logged or returned.
type BuildInput struct {
	Spec    ProviderSpec
	Key     string            // primary secret; empty for local servers
	Secrets map[string]string // named extra secrets (bedrock access/secret, ...)
}

// KindInfo is the contract for one provider kind.
type KindInfo struct {
	Kind string
	// Aliases are alternative config spellings that resolve to this kind.
	Aliases []string
	// DefaultWire is used when the spec does not name a wire.
	DefaultWire message.WireFormat
	// Wires restricts which wire families the kind may advertise. Empty means
	// the OpenAI family (completions, responses, azure responses, codex).
	Wires []message.WireFormat
	// SecretRequired rejects a spec with no resolvable primary secret.
	SecretRequired bool
	// BaseURLRequired rejects a spec with no base URL (compat, azure, ...).
	BaseURLRequired bool
	// Options lists the non-secret option keys the kind accepts. Any other key
	// is WF2007 so a typo cannot silently do nothing.
	Options []string
	// Required lists option keys that must be present.
	Required []string
	Build    func(BuildInput) (provider.LanguageModel, error)
}

// optString returns a string option, or "" when absent or mistyped.
func (b BuildInput) optString(key string) string {
	s, _ := b.Spec.Options[key].(string)
	return s
}

func (b BuildInput) optBool(key string) bool {
	v, _ := b.Spec.Options[key].(bool)
	return v
}

func (b BuildInput) optStrings(key string) []string {
	switch v := b.Spec.Options[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// buildSimple adapts the uniform goai signature
// (Chat(model, ...Option) with WithAPIKey/WithBaseURL/WithHeaders) into a
// builder. Every simple provider in goai shares that exact shape.
func buildSimple[O any](
	chat func(string, ...O) provider.LanguageModel,
	withKey func(string) O,
	withURL func(string) O,
	withHeaders func(map[string]string) O,
) func(BuildInput) (provider.LanguageModel, error) {
	return func(b BuildInput) (provider.LanguageModel, error) {
		var opts []O
		if b.Key != "" && withKey != nil {
			opts = append(opts, withKey(b.Key))
		}
		if b.Spec.BaseURL != "" && withURL != nil {
			opts = append(opts, withURL(b.Spec.BaseURL))
		}
		if len(b.Spec.Headers) > 0 && withHeaders != nil {
			opts = append(opts, withHeaders(b.Spec.Headers))
		}
		return chat(b.Spec.Model, opts...), nil
	}
}

func buildOllama(b BuildInput) (provider.LanguageModel, error) {
	var opts []ollama.Option
	if b.Spec.BaseURL != "" {
		opts = append(opts, ollama.WithBaseURL(b.Spec.BaseURL))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, ollama.WithHeaders(b.Spec.Headers))
	}
	return ollama.Chat(b.Spec.Model, opts...), nil
}

func buildRunpod(b BuildInput) (provider.LanguageModel, error) {
	var opts []runpod.Option
	if b.Key != "" {
		opts = append(opts, runpod.WithAPIKey(b.Key))
	}
	if b.Spec.BaseURL != "" {
		opts = append(opts, runpod.WithBaseURL(b.Spec.BaseURL))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, runpod.WithHeaders(b.Spec.Headers))
	}
	return runpod.Chat(b.optString("endpoint_id"), b.Spec.Model, opts...), nil
}

func buildBedrock(b BuildInput) (provider.LanguageModel, error) {
	if b.Secrets["bearer"] == "" && (b.Secrets["access_key"] == "" || b.Secrets["secret_key"] == "") {
		return nil, &wfcore.WFError{Code: wfcore.WF6300, Op: "provider_missing_credential",
			Msg:  "kind \"bedrock\" needs secrets.bearer or secrets.access_key+secret_key",
			Hint: "set them under [plugins.options.provider.goai.providers.<name>.secrets]"}
	}
	var opts []bedrock.Option
	if r := b.optString("region"); r != "" {
		opts = append(opts, bedrock.WithRegion(r))
	}
	// SigV4 (access+secret) or a bearer token; either authenticates the call.
	if a := b.Secrets["access_key"]; a != "" {
		opts = append(opts, bedrock.WithAccessKey(a))
	}
	if s := b.Secrets["secret_key"]; s != "" {
		opts = append(opts, bedrock.WithSecretKey(s))
	}
	if t := b.Secrets["session_token"]; t != "" {
		opts = append(opts, bedrock.WithSessionToken(t))
	}
	if bt := b.Secrets["bearer"]; bt != "" {
		opts = append(opts, bedrock.WithBearerToken(bt))
	}
	if b.Spec.BaseURL != "" {
		opts = append(opts, bedrock.WithBaseURL(b.Spec.BaseURL))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, bedrock.WithHeaders(b.Spec.Headers))
	}
	return bedrock.Chat(b.Spec.Model, opts...), nil
}

func buildVertex(b BuildInput) (provider.LanguageModel, error) {
	var opts []vertex.Option
	if b.Key != "" {
		opts = append(opts, vertex.WithAPIKey(b.Key))
	}
	if p := b.optString("project"); p != "" {
		opts = append(opts, vertex.WithProject(p))
	}
	if l := b.optString("location"); l != "" {
		opts = append(opts, vertex.WithLocation(l))
	}
	if b.optBool("native_gemini") {
		opts = append(opts, vertex.WithNativeGemini())
	}
	if b.Spec.BaseURL != "" {
		opts = append(opts, vertex.WithBaseURL(b.Spec.BaseURL))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, vertex.WithHeaders(b.Spec.Headers))
	}
	return vertex.Chat(b.Spec.Model, opts...), nil
}

func buildGoogle(b BuildInput) (provider.LanguageModel, error) {
	if b.Spec.Wire == message.WireGoogleInteractions {
		var opts []googleinteractions.Option
		if b.Key != "" {
			opts = append(opts, googleinteractions.WithAPIKey(b.Key))
		}
		if b.Spec.BaseURL != "" {
			opts = append(opts, googleinteractions.WithBaseURL(b.Spec.BaseURL))
		}
		if len(b.Spec.Headers) > 0 {
			opts = append(opts, googleinteractions.WithHeaders(b.Spec.Headers))
		}
		return googleinteractions.Chat(b.Spec.Model, opts...), nil
	}
	var opts []google.Option
	if b.Key != "" {
		opts = append(opts, google.WithAPIKey(b.Key))
	}
	// A configured project routes through Vertex AI instead of the public API.
	if p := b.optString("project"); p != "" {
		opts = append(opts, google.WithVertex(p, b.optString("location")))
	}
	if b.Spec.BaseURL != "" {
		opts = append(opts, google.WithBaseURL(b.Spec.BaseURL))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, google.WithHeaders(b.Spec.Headers))
	}
	return google.Chat(b.Spec.Model, opts...), nil
}

func buildAzure(b BuildInput) (provider.LanguageModel, error) {
	var opts []azure.Option
	if b.Key != "" {
		opts = append(opts, azure.WithAPIKey(b.Key))
	}
	endpoint := b.Spec.BaseURL
	if endpoint == "" {
		endpoint = b.optString("endpoint")
	}
	if endpoint != "" {
		opts = append(opts, azure.WithEndpoint(endpoint))
	}
	if v := b.optString("api_version"); v != "" {
		opts = append(opts, azure.WithAPIVersion(v))
	}
	if b.optBool("use_max_completion_tokens") {
		opts = append(opts, azure.WithUseMaxCompletionTokens(true))
	}
	if b.optBool("deployment_based_urls") {
		opts = append(opts, azure.WithDeploymentBasedURLs(true))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, azure.WithHeaders(b.Spec.Headers))
	}
	return azure.Chat(b.Spec.Model, opts...), nil
}

func buildCloudflare(b BuildInput) (provider.LanguageModel, error) {
	var opts []cloudflare.Option
	if b.Key != "" {
		opts = append(opts, cloudflare.WithAPIKey(b.Key))
	}
	if id := b.optString("account_id"); id != "" {
		opts = append(opts, cloudflare.WithAccountID(id))
	}
	if b.Spec.BaseURL != "" {
		opts = append(opts, cloudflare.WithBaseURL(b.Spec.BaseURL))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, cloudflare.WithHeaders(b.Spec.Headers))
	}
	return cloudflare.Chat(b.Spec.Model, opts...), nil
}

func buildOpenRouter(b BuildInput) (provider.LanguageModel, error) {
	var opts []openrouter.Option
	if b.Key != "" {
		opts = append(opts, openrouter.WithAPIKey(b.Key))
	}
	if b.Spec.BaseURL != "" {
		opts = append(opts, openrouter.WithBaseURL(b.Spec.BaseURL))
	}
	if r := b.optString("route"); r != "" {
		opts = append(opts, openrouter.WithRoute(r))
	}
	if s := b.optString("session_id"); s != "" {
		opts = append(opts, openrouter.WithSessionID(s))
	}
	if rp := b.optStrings("provider_routing"); len(rp) > 0 {
		opts = append(opts, openrouter.WithProviderRouting(rp...))
	}
	if b.optBool("use_max_completion_tokens") {
		opts = append(opts, openrouter.WithUseMaxCompletionTokens(true))
	}
	if len(b.Spec.Headers) > 0 {
		opts = append(opts, openrouter.WithHeaders(b.Spec.Headers))
	}
	return openrouter.Chat(b.Spec.Model, opts...), nil
}

// kinds is the single source of truth for provider kinds. The order is the
// documentation order; lookups go through kindIndex.
var kinds = []KindInfo{
	{Kind: "openai", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: false,
		Options:        []string{"base_url", "use_max_completion_tokens"},
		Build:          buildSimple(openai.Chat, openai.WithAPIKey, openai.WithBaseURL, openai.WithHeaders)},

	{Kind: "anthropic", DefaultWire: message.WireAnthropicMessages,
		Wires:          []message.WireFormat{message.WireAnthropicMessages},
		SecretRequired: true,
		Options:        []string{"base_url", "prompt_cache"},
		Build:          buildSimple(anthropic.Chat, anthropic.WithAPIKey, anthropic.WithBaseURL, anthropic.WithHeaders)},

	{Kind: "xai", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(xai.Chat, xai.WithAPIKey, xai.WithBaseURL, xai.WithHeaders)},

	{Kind: "deepseek", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(deepseek.Chat, deepseek.WithAPIKey, deepseek.WithBaseURL, deepseek.WithHeaders)},

	{Kind: "groq", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(groq.Chat, groq.WithAPIKey, groq.WithBaseURL, groq.WithHeaders)},

	{Kind: "mistral", DefaultWire: message.WireMistralConversations,
		Wires:          []message.WireFormat{message.WireMistralConversations, message.WireOpenAIChatCompletions},
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(mistral.Chat, mistral.WithAPIKey, mistral.WithBaseURL, mistral.WithHeaders)},

	{Kind: "cohere", DefaultWire: message.WireCohereV2,
		Wires:          []message.WireFormat{message.WireCohereV2},
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(cohere.Chat, cohere.WithAPIKey, cohere.WithBaseURL, cohere.WithHeaders)},

	{Kind: "google", Aliases: []string{"gemini"}, DefaultWire: message.WireGoogleGenerativeAI,
		Wires:   []message.WireFormat{message.WireGoogleGenerativeAI, message.WireGoogleInteractions},
		Options: []string{"base_url", "project", "location"},
		Build:   buildGoogle},

	{Kind: "vertex", Aliases: []string{"google-vertex"}, DefaultWire: message.WireGoogleVertex,
		Wires:   []message.WireFormat{message.WireGoogleVertex},
		Options: []string{"base_url", "project", "location", "native_gemini"},
		Build:   buildVertex},

	{Kind: "bedrock", Aliases: []string{"aws-bedrock"}, DefaultWire: message.WireBedrockConverse,
		Wires:    []message.WireFormat{message.WireBedrockConverse},
		Options:  []string{"base_url", "region"},
		Required: []string{"region"},
		Build:    buildBedrock},

	{Kind: "azure", Aliases: []string{"azure-openai"}, DefaultWire: message.WireAzureOpenAIResponses,
		Wires:          []message.WireFormat{message.WireAzureOpenAIResponses, message.WireOpenAIResponses, message.WireOpenAIChatCompletions},
		SecretRequired: true,
		Options:        []string{"base_url", "endpoint", "api_version", "use_max_completion_tokens", "deployment_based_urls"},
		Build:          buildAzure},

	{Kind: "cloudflare", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url", "account_id"},
		Required:       []string{"account_id"},
		Build:          buildCloudflare},

	{Kind: "openrouter", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url", "route", "session_id", "provider_routing", "use_max_completion_tokens"},
		Build:          buildOpenRouter},

	{Kind: "together", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(together.Chat, together.WithAPIKey, together.WithBaseURL, together.WithHeaders)},

	{Kind: "fireworks", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(fireworks.Chat, fireworks.WithAPIKey, fireworks.WithBaseURL, fireworks.WithHeaders)},

	{Kind: "cerebras", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(cerebras.Chat, cerebras.WithAPIKey, cerebras.WithBaseURL, cerebras.WithHeaders)},

	{Kind: "perplexity", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(perplexity.Chat, perplexity.WithAPIKey, perplexity.WithBaseURL, perplexity.WithHeaders)},

	{Kind: "deepinfra", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(deepinfra.Chat, deepinfra.WithAPIKey, deepinfra.WithBaseURL, deepinfra.WithHeaders)},

	{Kind: "nvidia", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(nvidia.Chat, nvidia.WithAPIKey, nvidia.WithBaseURL, nvidia.WithHeaders)},

	{Kind: "heabsy", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(heabsy.Chat, heabsy.WithAPIKey, heabsy.WithBaseURL, heabsy.WithHeaders)},

	{Kind: "cheaperinference", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(cheaperinference.Chat, cheaperinference.WithAPIKey, cheaperinference.WithBaseURL, cheaperinference.WithHeaders)},

	{Kind: "fptcloud", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(fptcloud.Chat, fptcloud.WithAPIKey, fptcloud.WithBaseURL, fptcloud.WithHeaders)},

	{Kind: "requesty", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(requesty.Chat, requesty.WithAPIKey, requesty.WithBaseURL, requesty.WithHeaders)},

	{Kind: "runcrate", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(runcrate.Chat, runcrate.WithAPIKey, runcrate.WithBaseURL, runcrate.WithHeaders)},

	{Kind: "opper", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url"},
		Build:          buildSimple(opper.Chat, opper.WithAPIKey, opper.WithBaseURL, opper.WithHeaders)},

	{Kind: "minimax", DefaultWire: message.WireAnthropicMessages,
		Wires:          []message.WireFormat{message.WireAnthropicMessages},
		SecretRequired: true,
		Options:        []string{"base_url", "prompt_cache"},
		Build:          buildSimple(minimax.Chat, minimax.WithAPIKey, minimax.WithBaseURL, minimax.WithHeaders)},

	{Kind: "runpod", DefaultWire: message.WireOpenAIChatCompletions,
		SecretRequired: true,
		Options:        []string{"base_url", "endpoint_id"},
		Required:       []string{"endpoint_id"},
		Build:          buildRunpod},

	{Kind: "vllm", DefaultWire: message.WireOpenAIChatCompletions,
		Options: []string{"base_url"},
		Build:   buildSimple(vllm.Chat, vllm.WithAPIKey, vllm.WithBaseURL, vllm.WithHeaders)},

	{Kind: "llamacpp", DefaultWire: message.WireOpenAIChatCompletions,
		Options: []string{"base_url"},
		Build:   buildSimple(llamacpp.Chat, llamacpp.WithAPIKey, llamacpp.WithBaseURL, llamacpp.WithHeaders)},

	{Kind: "ollama", DefaultWire: message.WireOllamaChat,
		Wires:   []message.WireFormat{message.WireOllamaChat},
		Options: []string{"base_url"},
		Build:   buildOllama},

	// compat is the escape hatch for any OpenAI-compatible gateway that has no
	// dedicated adapter above (LiteLLM, LocalAI, a corporate proxy).
	{Kind: "compat", Aliases: []string{"openai-compatible"}, DefaultWire: message.WireOpenAIChatCompletions,
		Wires: []message.WireFormat{
			message.WireOpenAIChatCompletions, message.WireOpenAIResponses,
			message.WireAzureOpenAIResponses, message.WireOpenAICodexResponses,
			message.WirePiMessages,
		},
		BaseURLRequired: true,
		Options:         []string{"base_url", "use_max_completion_tokens"},
		Build: func(b BuildInput) (provider.LanguageModel, error) {
			if b.Spec.Wire == message.WirePiMessages {
				var opts []pi.Option
				if b.Key != "" {
					opts = append(opts, pi.WithAPIKey(b.Key))
				}
				opts = append(opts, pi.WithBaseURL(b.Spec.BaseURL))
				if len(b.Spec.Headers) > 0 {
					opts = append(opts, pi.WithHeaders(b.Spec.Headers))
				}
				return pi.Chat(b.Spec.Model, opts...), nil
			}
			var opts []compat.Option
			if b.Key != "" {
				opts = append(opts, compat.WithAPIKey(b.Key))
			}
			opts = append(opts, compat.WithBaseURL(b.Spec.BaseURL))
			if len(b.Spec.Headers) > 0 {
				opts = append(opts, compat.WithHeaders(b.Spec.Headers))
			}
			return compat.Chat(b.Spec.Model, opts...), nil
		}},
}

var kindIndex = func() map[string]*KindInfo {
	m := make(map[string]*KindInfo, len(kinds)*2)
	for i := range kinds {
		k := &kinds[i]
		m[k.Kind] = k
		for _, a := range k.Aliases {
			m[a] = k
		}
	}
	return m
}()

// LookupKind resolves a config kind (including aliases).
func LookupKind(kind string) (*KindInfo, bool) {
	k, ok := kindIndex[strings.ToLower(strings.TrimSpace(kind))]
	return k, ok
}

// Kinds returns the canonical kind names, sorted.
func Kinds() []string {
	out := make([]string, 0, len(kinds))
	for i := range kinds {
		out = append(out, kinds[i].Kind)
	}
	sort.Strings(out)
	return out
}

// AcceptsWire reports whether the kind may advertise w.
func (k *KindInfo) AcceptsWire(w message.WireFormat) bool {
	if len(k.Wires) > 0 {
		for _, x := range k.Wires {
			if x == w {
				return true
			}
		}
		return false
	}
	switch w {
	case message.WireOpenAIChatCompletions, message.WireOpenAIResponses,
		message.WireAzureOpenAIResponses, message.WireOpenAICodexResponses:
		return true
	}
	return false
}

// ResolveWire picks the wire for a spec: the explicit value, else the kind
// default. It returns WF2007 when the kind cannot speak the requested wire.
func (k *KindInfo) ResolveWire(spec ProviderSpec) (message.WireFormat, error) {
	w := spec.Wire
	if w == "" {
		w = k.DefaultWire
	}
	if !WireSupported(w) {
		return "", errProvider(wfcore.WF2006, "unknown wire_format "+string(w))
	}
	if !k.AcceptsWire(w) {
		return "", &wfcore.WFError{Code: wfcore.WF2007, Op: "provider_wire_mismatch",
			Msg:  fmt.Sprintf("kind %q cannot speak wire %q", k.Kind, w),
			Hint: "remove wire to use the kind default (" + string(k.DefaultWire) + ")"}
	}
	return w, nil
}

// Validate checks options, base URL and secrets against the contract.
func (k *KindInfo) Validate(b BuildInput) error {
	allowed := make(map[string]bool, len(k.Options))
	for _, o := range k.Options {
		allowed[o] = true
	}
	for key := range b.Spec.Options {
		if !allowed[key] {
			return &wfcore.WFError{Code: wfcore.WF2007, Op: "provider_unknown_option",
				Msg:  fmt.Sprintf("kind %q does not accept option %q", k.Kind, key),
				Hint: "allowed: " + strings.Join(k.Options, ", ") + " (base_url is a top-level key)"}
		}
	}
	for _, req := range k.Required {
		if b.optString(req) == "" {
			return &wfcore.WFError{Code: wfcore.WF2007, Op: "provider_missing_option",
				Msg: fmt.Sprintf("kind %q requires option %q", k.Kind, req)}
		}
	}
	if k.BaseURLRequired && b.Spec.BaseURL == "" {
		return &wfcore.WFError{Code: wfcore.WF2007, Op: "provider_missing_base_url",
			Msg: fmt.Sprintf("kind %q requires base_url", k.Kind)}
	}
	if k.SecretRequired && b.Key == "" && len(b.Secrets) == 0 {
		return &wfcore.WFError{Code: wfcore.WF6300, Op: "provider_missing_credential",
			Msg:  fmt.Sprintf("kind %q requires a credential", k.Kind),
			Hint: "set api_key.credential (wf credentials add) or api_key_env"}
	}
	return nil
}
