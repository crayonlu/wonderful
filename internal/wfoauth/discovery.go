package wfoauth

import (
	"context"
	"net/url"
	"strings"
)

// protectedResource is the RFC 9728 document.
type protectedResource struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

// metadata is the RFC 8414 authorization-server document.
type metadata struct {
	Issuer                  string   `json:"issuer"`
	AuthorizationEndpoint   string   `json:"authorization_endpoint"`
	TokenEndpoint           string   `json:"token_endpoint"`
	RegistrationEndpoint    string   `json:"registration_endpoint"`
	CodeChallengeMethods    []string `json:"code_challenge_methods_supported"`
	ScopesSupported         []string `json:"scopes_supported"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_methods_supported"`
}

// supportsS256 reports whether the AS advertises PKCE S256. An AS that omits the
// field is assumed to accept S256 (the spec requires it for public clients).
func (m metadata) supportsS256() bool {
	if len(m.CodeChallengeMethods) == 0 {
		return true
	}
	for _, x := range m.CodeChallengeMethods {
		if x == "S256" {
			return true
		}
	}
	return false
}

// discover resolves the authorization-server metadata for a protected resource.
// It tries the RFC 9728 document first (which names the issuer), then falls back
// to the MCP URL's own origin, as pi does.
func (c *Config) discover(ctx context.Context) (metadata, error) {
	var pr protectedResource
	u, err := url.Parse(c.ServerURL)
	if err != nil {
		return metadata{}, failure("invalid server url", nil)
	}
	// RFC 9728: {resource}/.well-known/oauth-protected-resource
	resURL := strings.TrimRight(c.ServerURL, "/") + "/.well-known/oauth-protected-resource"
	if _, err := c.getJSON(ctx, resURL, &pr); err != nil {
		// Some deployments publish it on the origin instead of the full path.
		origin := u.Scheme + "://" + u.Host
		if _, err2 := c.getJSON(ctx, origin+"/.well-known/oauth-protected-resource", &pr); err2 != nil {
			// Neither document exists: treat the MCP origin as the issuer.
			pr.AuthorizationServers = []string{origin}
		}
	}
	issuer := u.Scheme + "://" + u.Host
	if len(pr.AuthorizationServers) > 0 {
		issuer = pr.AuthorizationServers[0]
	}
	var meta metadata
	if _, err := c.getJSON(ctx, strings.TrimRight(issuer, "/")+"/.well-known/oauth-authorization-server", &meta); err != nil {
		if meta.AuthorizationEndpoint == "" {
			return metadata{}, failure("authorization server metadata unavailable", err)
		}
	}
	if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
		return metadata{}, failure("authorization server metadata is missing endpoints", nil)
	}
	return meta, nil
}
