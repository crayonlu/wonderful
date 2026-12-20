// Package wfcredentials implements CredentialStore strategies (issue 0505).
package wfcredentials

import (
	"context"
	"os"
	"strings"
	"unicode"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// EnvStore resolves a CredentialRef from an environment variable. The mapping is
// WF_CREDENTIAL_<UPPER_SANITIZED_REF>; "env:NAME" is an explicit escape hatch.
// Only the env name ever appears in errors.
type EnvStore struct {
	Lookup func(string) (string, bool)
}

// NewEnvStore returns a store backed by os.LookupEnv.
func NewEnvStore() *EnvStore { return &EnvStore{Lookup: os.LookupEnv} }

// EnvName maps a ref to its environment variable name.
func EnvName(ref wfcore.CredentialRef) string {
	s := string(ref)
	if strings.HasPrefix(s, "env:") {
		return strings.TrimPrefix(s, "env:")
	}
	var b strings.Builder
	b.WriteString("WF_CREDENTIAL_")
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Resolve returns a redacted SecretHandle or WF6300 (never includes the value).
func (s *EnvStore) Resolve(_ context.Context, ref wfcore.CredentialRef) (*wfcore.SecretHandle, error) {
	name := EnvName(ref)
	lookup := s.Lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	v, ok := lookup(name)
	if !ok || v == "" {
		return nil, &wfcore.WFError{
			Code: wfcore.WF6300, Op: "credential_not_found",
			Msg:  "credential ref " + string(ref) + " is not set",
			Hint: "set " + name + " (or use a credential store)",
		}
	}
	return wfcore.NewSecretHandle(ref, v), nil
}

// Refresh is a no-op for the environment strategy.
func (s *EnvStore) Refresh(context.Context) error { return nil }
