package wfoauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// pkce is one RFC 7636 verifier/challenge pair plus the OAuth state value.
type pkce struct {
	Verifier  string
	Challenge string
	State     string
}

func newPKCE() (pkce, error) {
	v, err := randomToken(32)
	if err != nil {
		return pkce{}, err
	}
	s, err := randomToken(16)
	if err != nil {
		return pkce{}, err
	}
	sum := sha256.Sum256([]byte(v))
	return pkce{
		Verifier:  v,
		Challenge: base64.RawURLEncoding.EncodeToString(sum[:]),
		State:     s,
	}, nil
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// randomHex is used for non-secret identifiers such as the client id suffix.
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
