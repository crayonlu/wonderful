package message

import (
	"fmt"
	"sync"
)

// WireFormat names a provider wire format (the pre-canonical representation).
//
// This list is the full current family set, taken from pi's KnownApi
// (refs/pi/packages/ai/src/types.ts:66-78) plus Ollama/Cohere which pi reaches via
// other paths. "openai-compatible" vendors (DeepSeek, Groq, Together, Fireworks,
// xAI, OpenRouter, ...) all speak WireOpenAIChatCompletions.
//
// A wire family is only a name here; the actual decode/encode implementation is
// an adapter over an existing SDK (ADR 0004, github.com/zendev-sh/goai), never
// hand-written in this repo.
type WireFormat string

const (
	WireOpenAIChatCompletions WireFormat = "openai-completions"
	WireOpenAIResponses       WireFormat = "openai-responses"
	WireAzureOpenAIResponses  WireFormat = "azure-openai-responses"
	WireOpenAICodexResponses  WireFormat = "openai-codex-responses"
	WireAnthropicMessages     WireFormat = "anthropic-messages"
	WireBedrockConverse       WireFormat = "bedrock-converse-stream"
	WireGoogleGenerativeAI    WireFormat = "google-generative-ai"
	WireGoogleVertex          WireFormat = "google-vertex"
	WireGoogleInteractions    WireFormat = "google-interactions"
	WireMistralConversations  WireFormat = "mistral-conversations"
	WirePiMessages            WireFormat = "pi-messages"
	WireOllamaChat            WireFormat = "ollama-chat"
	WireCohereV2              WireFormat = "cohere-v2"

	// WireOpenAICompatible is the umbrella name of the OpenAI chat-completions
	// family used by OpenAI-compatible vendors. Kept as an alias.
	WireOpenAICompatible = WireOpenAIChatCompletions
)

var allWireFormats = []WireFormat{
	WireOpenAIChatCompletions, WireOpenAIResponses, WireAzureOpenAIResponses,
	WireOpenAICodexResponses, WireAnthropicMessages, WireBedrockConverse,
	WireGoogleGenerativeAI, WireGoogleVertex, WireGoogleInteractions,
	WireMistralConversations, WirePiMessages, WireOllamaChat, WireCohereV2,
}

// AllWireFormats returns the complete, fixed wire-format family list.
func AllWireFormats() []WireFormat { return append([]WireFormat(nil), allWireFormats...) }

// Codec is the ONE wire boundary of the message layer.
// Everything downstream speaks canonical Message; provider-native structures
// (all WireFormat families above) exist only inside a Codec.
type Codec interface {
	Name() WireFormat
	Decode(raw []byte) ([]Message, error)  // wire -> canonical
	Encode(msgs []Message) ([]byte, error) // canonical -> wire
}

// CodecRegistry is the process-wide map of wire format -> Codec.
type CodecRegistry struct {
	mu     sync.RWMutex
	codecs map[WireFormat]Codec
}

// NewCodecRegistry returns an empty registry.
func NewCodecRegistry() *CodecRegistry {
	return &CodecRegistry{codecs: map[WireFormat]Codec{}}
}

// Register adds a codec (a duplicate name is a programming error).
func (r *CodecRegistry) Register(c Codec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.codecs[c.Name()]; ok {
		return fmt.Errorf("message: codec %q already registered", c.Name())
	}
	r.codecs[c.Name()] = c
	return nil
}

// Codec looks a wire format up.
func (r *CodecRegistry) Codec(name WireFormat) (Codec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.codecs[name]
	return c, ok
}
