package message

import "bytes"

// SystemPrompt is a frozen byte prefix. Its bytes are copied on construction and
// on read: neither the caller's original slice nor any later code can change it.
type SystemPrompt struct {
	b []byte
}

// NewSystemPrompt makes a frozen SystemPrompt from a byte slice (defensive copy).
func NewSystemPrompt(b []byte) SystemPrompt {
	return SystemPrompt{b: append([]byte(nil), b...)}
}

// Bytes returns a defensive copy of the frozen bytes.
func (s SystemPrompt) Bytes() []byte { return append([]byte(nil), s.b...) }

// Len returns the number of bytes.
func (s SystemPrompt) Len() int { return len(s.b) }

// Equal reports byte-for-byte equality.
func (s SystemPrompt) Equal(other SystemPrompt) bool { return bytes.Equal(s.b, other.b) }

// CheckSystemPrefix returns WF4003 when a later SystemPrompt would change the bytes.
func CheckSystemPrefix(before, after SystemPrompt) error {
	if !before.Equal(after) {
		return errSystemPrefixDrift()
	}
	return nil
}
