// Package wfoauth implements the OAuth 2.1 client used by the MCP HTTP
// transport (issue 0604): protected-resource discovery (RFC 9728),
// authorization-server metadata (RFC 8414), dynamic client registration
// (RFC 7591), PKCE (RFC 7636) and refresh (RFC 6749 §6).
//
// It is deliberately independent of wfmcp: the MCP client consumes only a
// `func(context.Context) (string, error)` token source, which is the same shape
// its transport already expects.
package wfoauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is one server's authorization settings.
type Config struct {
	// ServerURL is the MCP endpoint the token is for.
	ServerURL string
	// ClientName is shown on the consent screen when DCR runs.
	ClientName string
	// ClientID skips dynamic registration for servers that do not support it.
	ClientID string
	// ClientSecret is sent with the token request when the AS requires it.
	ClientSecret string
	// Scope requests additional scopes; empty uses the AS default.
	Scope string
	// RedirectPort pins the loopback port; 0 picks one.
	RedirectPort int
	// HTTPClient is used for every AS call (default 30s).
	HTTPClient *http.Client
	// OpenURL opens the consent page. When nil, ReadCode is used.
	OpenURL func(string) error
	// ReadCode is the headless fallback: it receives the URL to visit and
	// returns the authorization code the user pasted.
	ReadCode func(ctx context.Context, authURL string) (string, error)
	// Store persists the token blob; Ref names the slot.
	Store wfcore.CredentialStore
	Ref   wfcore.CredentialRef

	now func() time.Time
}

// TokenFunc returns a valid access token, refreshing or re-authorizing as needed.
type TokenFunc func(context.Context) (string, error)

func (c *Config) normalize() {
	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if c.ClientName == "" {
		c.ClientName = "wonderful"
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.Ref == "" && c.ServerURL != "" {
		c.Ref = wfcore.CredentialRef("oauth/" + hostOf(c.ServerURL))
	}
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "server"
	}
	return strings.ReplaceAll(u.Host, ":", "_")
}

// failure builds the one error code this package returns. It never carries a
// token or a secret: only the stage and, at most, an HTTP status.
func failure(stage string, err error) error {
	msg := "mcp oauth: " + stage
	if err != nil {
		msg += ": " + err.Error()
	}
	return &wfcore.WFError{Code: wfcore.WF6605, Op: "mcp_oauth", Msg: msg,
		Hint: "run `wf mcp auth <server>` to authorize interactively"}
}

// getJSON performs one GET and decodes the body into v.
func (c *Config) getJSON(ctx context.Context, rawURL string, v any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.HTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
		return res.StatusCode, fmt.Errorf("status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return res.StatusCode, err
	}
	return res.StatusCode, json.Unmarshal(body, v)
}

// postForm performs one form POST and decodes the JSON reply. Non-2xx becomes
// an error carrying the RFC 6749 error code, never the response body verbatim.
func (c *Config) postForm(ctx context.Context, endpoint string, form url.Values, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Error != "" {
			return fmt.Errorf("status %d (%s)", res.StatusCode, e.Error)
		}
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return json.Unmarshal(body, v)
}
