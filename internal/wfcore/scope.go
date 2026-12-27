package wfcore

import (
	"context"
	"os"
)

// ScopeKey identifies one per-session value injected into a plugin graph via
// context.Context (ADR 0010 / issue 0806). Process-global environment variables
// are only a fallback for single-session CLI compatibility.
type ScopeKey string

const (
	ScopeSessionID  ScopeKey = "session_id"
	ScopeWorkspace  ScopeKey = "workspace"
	ScopeConfigPath ScopeKey = "config_path"
	ScopeSessionDir ScopeKey = "session_dir"
)

type scopeKey struct{ key ScopeKey }

// WithScopeValue attaches an immutable per-session value to ctx.
func WithScopeValue(ctx context.Context, key ScopeKey, val any) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, scopeKey{key: key}, val)
}

// ScopeValue returns the typed value stored under key, if present.
func ScopeValue[T any](ctx context.Context, key ScopeKey) (T, bool) {
	var zero T
	if ctx == nil {
		return zero, false
	}
	v, ok := ctx.Value(scopeKey{key: key}).(T)
	return v, ok
}

// ScopeString resolves a string from Scope, falling back to os.Getenv(envName)
// when the key is absent. Multiple concurrent graphs therefore never read or
// write each other's session id via the process environment.
func ScopeString(ctx context.Context, key ScopeKey, envName string) string {
	if v, ok := ScopeValue[string](ctx, key); ok && v != "" {
		return v
	}
	if envName == "" {
		return ""
	}
	return os.Getenv(envName)
}
