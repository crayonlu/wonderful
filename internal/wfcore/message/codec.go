package message

import (
	"fmt"
	"sync"
)

// WireFormat names a provider wire format (the pre-canonical representation).
type WireFormat string

const (
	WireOpenAICompatible  WireFormat = "openai-compatible"
	WireAnthropicMessages WireFormat = "anthropic-messages"
)

// Codec is the ONE wire boundary of the message layer.
// Everything downstream speaks canonical Message; provider-native structures
// (OpenAI-compatible, Anthropic Messages, ...) exist only inside a Codec.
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
