package wfoauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

// Source returns a token provider for one MCP server. The first call either
// reuses a stored token, refreshes it, or runs the authorization-code flow; the
// result is cached and reused until it nears expiry.
func Source(_ context.Context, c Config) (TokenFunc, error) {
	if strings.TrimSpace(c.ServerURL) == "" {
		return nil, failure("server url is required", nil)
	}
	c.normalize()
	s := &source{cfg: c}
	return s.token, nil
}

type source struct {
	cfg Config
	grp singleflight.Group
}

func (s *source) token(ctx context.Context) (string, error) {
	if t, ok := s.cfg.load(ctx); ok && t.valid(s.cfg.now()) {
		return t.AccessToken, nil
	}
	v, err, _ := s.grp.Do("token", func() (any, error) {
		// Another goroutine may have refreshed while we waited.
		if t, ok := s.cfg.load(ctx); ok && t.valid(s.cfg.now()) {
			return t.AccessToken, nil
		}
		if t, ok := s.cfg.load(ctx); ok && t.RefreshToken != "" && t.TokenURL != "" {
			if nt, rerr := s.refresh(ctx, t); rerr == nil {
				return nt.AccessToken, nil
			}
			// A rejected refresh token means the grant is gone: re-authorize.
		}
		nt, aerr := s.authorize(ctx)
		if aerr != nil {
			return "", aerr
		}
		return nt.AccessToken, nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

// refresh exchanges a refresh token. It never logs or wraps the token value.
func (s *source) refresh(ctx context.Context, t tokenBlob) (tokenBlob, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {t.RefreshToken},
		"client_id":     {t.ClientID},
		"resource":      {s.cfg.ServerURL},
	}
	if s.cfg.ClientSecret != "" {
		form.Set("client_secret", s.cfg.ClientSecret)
	}
	var out tokenResponse
	if err := s.cfg.postForm(ctx, t.TokenURL, form, &out); err != nil {
		return tokenBlob{}, failure("refresh failed", err)
	}
	nt := s.blobFrom(out, t)
	nt.TokenURL = t.TokenURL
	nt.ClientID = t.ClientID
	if err := s.cfg.save(ctx, nt); err != nil {
		return tokenBlob{}, err
	}
	return nt, nil
}

// authorize runs the RFC 6749 authorization-code flow with PKCE.
func (s *source) authorize(ctx context.Context) (tokenBlob, error) {
	meta, err := s.cfg.discover(ctx)
	if err != nil {
		return tokenBlob{}, err
	}
	if !meta.supportsS256() {
		return tokenBlob{}, failure("authorization server does not support PKCE S256", nil)
	}
	if s.cfg.ReadCode == nil && s.cfg.OpenURL == nil {
		return tokenBlob{}, failure("no browser and no code reader configured", nil)
	}
	p, err := newPKCE()
	if err != nil {
		return tokenBlob{}, failure("pkce", err)
	}
	lb, err := startLoopback(s.cfg.RedirectPort, p.State)
	if err != nil {
		return tokenBlob{}, err
	}
	defer lb.close()

	clientID := s.cfg.ClientID
	prev, hadPrev := s.cfg.load(ctx)
	if clientID == "" && hadPrev {
		clientID = prev.ClientID
	}
	if clientID == "" {
		clientID, err = s.register(ctx, meta, lb.Redirect)
		if err != nil {
			return tokenBlob{}, err
		}
		// Persist the registration immediately: reusing it avoids a new client
		// per run even if the user never finishes the flow.
		_ = s.cfg.save(ctx, tokenBlob{ClientID: clientID, TokenURL: meta.TokenEndpoint})
		s.cfg.ClientID = clientID
	}

	authURL := buildAuthURL(meta, clientID, lb.Redirect, p, s.cfg.Scope, s.cfg.ServerURL)
	code, err := s.obtainCode(ctx, lb, authURL)
	if err != nil {
		return tokenBlob{}, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {lb.Redirect},
		"client_id":     {clientID},
		"code_verifier": {p.Verifier},
		"resource":      {s.cfg.ServerURL},
	}
	if s.cfg.ClientSecret != "" {
		form.Set("client_secret", s.cfg.ClientSecret)
	}
	var out tokenResponse
	if err := s.cfg.postForm(ctx, meta.TokenEndpoint, form, &out); err != nil {
		return tokenBlob{}, failure("token exchange failed", err)
	}
	t := s.blobFrom(out, tokenBlob{})
	t.ClientID = clientID
	t.TokenURL = meta.TokenEndpoint
	if t.AccessToken == "" {
		return tokenBlob{}, failure("token endpoint returned no access token", nil)
	}
	if err := s.cfg.save(ctx, t); err != nil {
		return tokenBlob{}, err
	}
	return t, nil
}

// obtainCode opens the consent page (or asks for a pasted code) and waits for
// the redirect. A browser that fails to launch falls back to ReadCode instead
// of waiting forever.
func (s *source) obtainCode(ctx context.Context, lb *loopback, authURL string) (string, error) {
	openErr := make(chan error, 1)
	if s.cfg.OpenURL != nil {
		go func() { openErr <- s.cfg.OpenURL(authURL) }()
	} else {
		openErr <- fmt.Errorf("no browser")
	}
	for {
		select {
		case c := <-lb.code:
			return c, nil
		case e := <-lb.failure:
			return "", failure("authorization rejected: "+e, nil)
		case err := <-openErr:
			openErr = nil
			if s.cfg.ReadCode != nil {
				return s.cfg.ReadCode(ctx, authURL)
			}
			if err != nil {
				return "", failure("could not open the consent page", err)
			}
			// The browser opened; wait for the user to finish.
			select {
			case c := <-lb.code:
				return c, nil
			case e := <-lb.failure:
				return "", failure("authorization rejected: "+e, nil)
			case <-ctx.Done():
				return "", failure("authorization timed out", ctx.Err())
			}
		case <-ctx.Done():
			return "", failure("authorization timed out", ctx.Err())
		}
	}
}

// register performs RFC 7591 dynamic client registration.
func (s *source) register(ctx context.Context, meta metadata, redirect string) (string, error) {
	if meta.RegistrationEndpoint == "" {
		return "", failure("server requires a client_id but does not support dynamic registration", nil)
	}
	req := map[string]any{
		"client_name":                s.cfg.ClientName,
		"redirect_uris":              []string{redirect},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
	body, _ := json.Marshal(req)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RegistrationEndpoint, strings.NewReader(string(body)))
	if err != nil {
		return "", failure("registration request", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	res, err := s.cfg.HTTPClient.Do(httpReq)
	if err != nil {
		return "", failure("registration request", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", failure(fmt.Sprintf("registration rejected (status %d)", res.StatusCode), nil)
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", failure("registration response", err)
	}
	if out.ClientID == "" {
		return "", failure("registration returned no client_id", nil)
	}
	return out.ClientID, nil
}

// tokenResponse is the RFC 6749 §5.1 token endpoint reply.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// blobFrom converts a token reply into the stored shape, keeping the previous
// refresh token when the server does not rotate it.
func (s *source) blobFrom(out tokenResponse, prev tokenBlob) tokenBlob {
	t := tokenBlob{
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		ClientID:     prev.ClientID,
		Scope:        out.Scope,
	}
	if t.RefreshToken == "" {
		t.RefreshToken = prev.RefreshToken
	}
	if out.ExpiresIn > 0 {
		t.ExpiryUnix = s.cfg.now().Add(time.Duration(out.ExpiresIn) * time.Second).Unix()
	}
	return t
}

// buildAuthURL renders the consent URL. `resource` (RFC 8707) is included
// because an MCP server validates that the audience matches.
func buildAuthURL(m metadata, clientID, redirect string, p pkce, scope, resource string) string {
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"state":                 {p.State},
		"code_challenge":        {p.Challenge},
		"code_challenge_method": {"S256"},
		"resource":              {resource},
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	sep := "?"
	if strings.Contains(m.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return m.AuthorizationEndpoint + sep + q.Encode()
}
