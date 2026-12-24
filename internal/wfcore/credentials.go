package wfcore

import (
	"context"
	"fmt"
	"io"
	"sync/atomic"
)

// CredentialRef names a credential (e.g. "qiniu/main"); it is not a secret.
type CredentialRef string

var secretSerial uint64

// SecretHandle is a value object: the plaintext is private and every fmt verb
// renders a stable placeholder. Reveal is only for the outbound transport call.
type SecretHandle struct {
	ref   CredentialRef
	value string
	id    uint64
}

// NewSecretHandle wraps a plaintext secret. Callers must not log value.
func NewSecretHandle(ref CredentialRef, value string) *SecretHandle {
	return &SecretHandle{ref: ref, value: value, id: atomic.AddUint64(&secretSerial, 1)}
}

// Ref returns the non-secret reference name.
func (h *SecretHandle) Ref() CredentialRef { return h.ref }

// Reveal returns the plaintext. It must never be passed to a logger or error.
func (h *SecretHandle) Reveal() string { return h.value }

// String redacts.
func (h *SecretHandle) String() string {
	return fmt.Sprintf("[REDACTED:credential:%d]", h.id)
}

// Format makes every fmt verb (including %+v) redacted.
func (h *SecretHandle) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, h.String()) }

// GoString makes %#v redacted.
func (h *SecretHandle) GoString() string { return h.String() }

// CredentialStore resolves non-secret refs to SecretHandles.
type CredentialStore interface {
	Resolve(ctx context.Context, ref CredentialRef) (*SecretHandle, error)
	Refresh(ctx context.Context) error
}

// CredentialWriter is the optional write side. A store that can persist a value
// (the file store does) also implements it; a read-only store simply does not,
// and callers that need to save a refreshed token fail closed.
type CredentialWriter interface {
	Insert(ctx context.Context, ref CredentialRef, secret string) error
}
