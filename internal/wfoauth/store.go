package wfoauth

import (
	"context"
	"encoding/json"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// tokenBlob is what the credential store holds under Config.Ref. It is a JSON
// document because the store's value slot is a single string; every field is a
// secret or a routing hint, never a log line.
type tokenBlob struct {
	ClientID     string `json:"client_id,omitempty"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiryUnix   int64  `json:"expiry_unix,omitempty"`
	TokenURL     string `json:"token_url,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// valid reports whether the access token is usable for at least another minute.
func (t tokenBlob) valid(now time.Time) bool {
	if t.AccessToken == "" {
		return false
	}
	if t.ExpiryUnix == 0 {
		return true
	}
	return now.Add(60 * time.Second).Before(time.Unix(t.ExpiryUnix, 0))
}

// load reads the blob. A missing entry is not an error: it means "authorize".
func (c *Config) load(ctx context.Context) (tokenBlob, bool) {
	if c.Store == nil || c.Ref == "" {
		return tokenBlob{}, false
	}
	h, err := c.Store.Resolve(ctx, c.Ref)
	if err != nil || h == nil {
		return tokenBlob{}, false
	}
	var t tokenBlob
	if err := json.Unmarshal([]byte(h.Reveal()), &t); err != nil {
		return tokenBlob{}, false
	}
	return t, true
}

// save persists the blob. A read-only store keeps the token in memory only,
// which costs an interactive authorization on the next process.
func (c *Config) save(ctx context.Context, t tokenBlob) error {
	if c.Store == nil || c.Ref == "" {
		return nil
	}
	w, ok := c.Store.(wfcore.CredentialWriter)
	if !ok {
		return nil
	}
	b, err := json.Marshal(t)
	if err != nil {
		return failure("encode token", err)
	}
	if err := w.Insert(ctx, c.Ref, string(b)); err != nil {
		return failure("persist token", err)
	}
	return nil
}
