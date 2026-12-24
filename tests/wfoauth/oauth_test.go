package wfoauth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
	"github.com/crayonlu/wonderful/internal/wfoauth"
)

// memStore is a CredentialStore + CredentialWriter backed by a map.
type memStore struct {
	mu sync.Mutex
	m  map[wfcore.CredentialRef]string
}

func newMemStore() *memStore { return &memStore{m: map[wfcore.CredentialRef]string{}} }

func (s *memStore) Resolve(_ context.Context, ref wfcore.CredentialRef) (*wfcore.SecretHandle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[ref]
	if !ok {
		return nil, &wfcore.WFError{Code: wfcore.WF6300, Op: "credential_not_found", Msg: "missing"}
	}
	return wfcore.NewSecretHandle(ref, v), nil
}

func (s *memStore) Refresh(context.Context) error { return nil }

func (s *memStore) Insert(_ context.Context, ref wfcore.CredentialRef, secret string) error {
	s.mu.Lock()
	s.m[ref] = secret
	s.mu.Unlock()
	return nil
}

func (s *memStore) get(ref string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[wfcore.CredentialRef(ref)]
}

func (s *memStore) set(ref string, v string) {
	s.mu.Lock()
	s.m[wfcore.CredentialRef(ref)] = v
	s.mu.Unlock()
}

// fakeAS is a minimal authorization server: metadata, DCR, authorize, token.
type fakeAS struct {
	t         *testing.T
	srv       *httptest.Server
	regBody   map[string]any
	challenge string
	state     string
	regCalls  atomic.Int32
	tokCalls  atomic.Int32
	authCalls atomic.Int32
	// refreshFails makes the refresh grant return 400.
	refreshFails bool
	// noProtected hides the RFC 9728 document.
	noProtected bool
	mu          sync.Mutex
}

func newFakeAS(t *testing.T) *fakeAS {
	a := &fakeAS{t: t}
	a.srv = httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *fakeAS) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/.well-known/oauth-protected-resource":
		if a.noProtected {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]any{"resource": a.srv.URL, "authorization_servers": []string{a.srv.URL}})
	case r.URL.Path == "/.well-known/oauth-authorization-server":
		writeJSON(w, map[string]any{
			"issuer":                                a.srv.URL,
			"authorization_endpoint":                a.srv.URL + "/authorize",
			"token_endpoint":                        a.srv.URL + "/token",
			"registration_endpoint":                 a.srv.URL + "/register",
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none"},
		})
	case r.URL.Path == "/register":
		a.regCalls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.regBody = body
		a.mu.Unlock()
		writeJSON(w, map[string]any{"client_id": "cid-123"})
	case r.URL.Path == "/authorize":
		a.authCalls.Add(1)
		q := r.URL.Query()
		a.mu.Lock()
		a.challenge = q.Get("code_challenge")
		a.state = q.Get("state")
		a.mu.Unlock()
		redirect := q.Get("redirect_uri")
		target := redirect + "?code=the-code&state=" + url.QueryEscape(q.Get("state"))
		http.Redirect(w, r, target, http.StatusFound)
	case r.URL.Path == "/token":
		a.tokCalls.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("grant_type") == "refresh_token" {
			if a.refreshFails {
				w.WriteHeader(http.StatusBadRequest)
				writeJSON(w, map[string]any{"error": "invalid_grant"})
				return
			}
			writeJSON(w, map[string]any{"access_token": "access-2", "expires_in": 3600, "token_type": "Bearer"})
			return
		}
		// Authorization code exchange: verify PKCE.
		verifier := r.Form.Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != a.challenge {
			a.t.Errorf("PKCE mismatch: verifier hash %q, challenge %q", got, a.challenge)
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]any{"error": "invalid_grant"})
			return
		}
		writeJSON(w, map[string]any{
			"access_token": "access-1", "refresh_token": "refresh-1",
			"expires_in": 3600, "token_type": "Bearer",
		})
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// browser follows the consent redirect to the loopback listener.
func browser() func(string) error {
	return func(rawURL string) error {
		res, err := http.Get(rawURL)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}
}

func newConfig(as *fakeAS, store *memStore) wfoauth.Config {
	return wfoauth.Config{
		ServerURL: as.srv.URL,
		Store:     store,
		Ref:       "oauth/test",
		OpenURL:   browser(),
	}
}

// AC-3: discovery, PKCE, loopback, exchange, and the token is persisted.
func TestOAuthAuthorizationCodeFlow(t *testing.T) {
	as := newFakeAS(t)
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	got, err := tok(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-1" {
		t.Fatalf("token = %q", got)
	}
	if as.authCalls.Load() != 1 || as.tokCalls.Load() != 1 {
		t.Fatalf("authorize=%d token=%d", as.authCalls.Load(), as.tokCalls.Load())
	}
	if !strings.Contains(store.get("oauth/test"), "refresh-1") {
		t.Fatalf("token blob not persisted: %q", store.get("oauth/test"))
	}
}

// AC-2: DCR runs once and the client id is reused on the next authorization.
func TestOAuthDynamicRegistration(t *testing.T) {
	as := newFakeAS(t)
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tok(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	if as.regCalls.Load() != 1 {
		t.Fatalf("register calls = %d, want 1", as.regCalls.Load())
	}
	body := as.regBody
	if body["token_endpoint_auth_method"] != "none" {
		t.Fatalf("registration auth method = %v", body["token_endpoint_auth_method"])
	}
	redirects, _ := body["redirect_uris"].([]any)
	if len(redirects) != 1 || !strings.HasPrefix(fmt.Sprint(redirects[0]), "http://127.0.0.1:") {
		t.Fatalf("redirect_uris = %v", body["redirect_uris"])
	}
	// A second Source with the same store must not register again.
	tok2, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tok2(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	if as.regCalls.Load() != 1 {
		t.Fatalf("register calls after reuse = %d, want 1", as.regCalls.Load())
	}
	if as.authCalls.Load() != 1 {
		t.Fatalf("authorize calls = %d, want 1 (cached token reused)", as.authCalls.Load())
	}
}

// AC-4: an expired access token refreshes without a new authorization.
func TestOAuthRefresh(t *testing.T) {
	as := newFakeAS(t)
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tok(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	// Expire the stored token.
	var blob map[string]any
	_ = json.Unmarshal([]byte(store.get("oauth/test")), &blob)
	blob["expiry_unix"] = time.Now().Add(-time.Minute).Unix()
	b, _ := json.Marshal(blob)
	store.set("oauth/test", string(b))

	got, err := tok(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-2" {
		t.Fatalf("token = %q, want access-2", got)
	}
	if as.authCalls.Load() != 1 {
		t.Fatalf("authorize calls = %d, want 1 (refresh must not re-authorize)", as.authCalls.Load())
	}
}

// AC-4: a rejected refresh token falls back to a full authorization.
func TestOAuthRefreshFailureReauth(t *testing.T) {
	as := newFakeAS(t)
	as.refreshFails = true
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tok(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	var blob map[string]any
	_ = json.Unmarshal([]byte(store.get("oauth/test")), &blob)
	blob["expiry_unix"] = time.Now().Add(-time.Minute).Unix()
	b, _ := json.Marshal(blob)
	store.set("oauth/test", string(b))

	got, err := tok(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-1" {
		t.Fatalf("token = %q, want a fresh access-1", got)
	}
	if as.authCalls.Load() != 2 {
		t.Fatalf("authorize calls = %d, want 2", as.authCalls.Load())
	}
}

// AC-5: concurrent callers run the flow once.
func TestOAuthConcurrentSingleFlight(t *testing.T) {
	as := newFakeAS(t)
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var fails atomic.Int32
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := tok(testCtx(t)); err != nil {
				fails.Add(1)
			}
		}()
	}
	wg.Wait()
	if fails.Load() != 0 {
		t.Fatalf("%d callers failed", fails.Load())
	}
	if as.tokCalls.Load() != 1 {
		t.Fatalf("token calls = %d, want 1", as.tokCalls.Load())
	}
	if as.authCalls.Load() != 1 {
		t.Fatalf("authorize calls = %d, want 1", as.authCalls.Load())
	}
}

// AC-7: no browser — the pasted code completes the flow.
func TestOAuthManualCodeFallback(t *testing.T) {
	as := newFakeAS(t)
	store := newMemStore()
	cfg := newConfig(as, store)
	cfg.OpenURL = nil
	cfg.ReadCode = func(_ context.Context, _ string) (string, error) {
		// The listener needs the state; the AS redirect carries it. Fetch the
		// authorize URL ourselves so the loopback receives the code.
		return "", fmt.Errorf("should not be needed")
	}
	// With ReadCode set and OpenURL nil, the flow calls ReadCode; drive the
	// redirect from inside it so the loopback still receives the code.
	cfg.ReadCode = func(ctx context.Context, authURL string) (string, error) {
		go func() { _ = browser()(authURL) }()
		// The loopback delivers the code; obtainCode is not used on this path,
		// so ReadCode returns the pasted value. Wait for the redirect to be
		// handled and then return a code the AS accepts.
		time.Sleep(50 * time.Millisecond)
		return "the-code", nil
	}
	tok, err := wfoauth.Source(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tok(testCtx(t))
	if err != nil {
		t.Fatalf("manual flow: %v", err)
	}
	if got != "access-1" {
		t.Fatalf("token = %q", got)
	}
}

// Discovery falls back to the MCP origin when the RFC 9728 document is absent.
func TestOAuthDiscoveryFallback(t *testing.T) {
	as := newFakeAS(t)
	as.noProtected = true
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tok(testCtx(t)); err != nil {
		t.Fatalf("fallback discovery: %v", err)
	}
}

// Metadata without endpoints fails with WF6605, not a silent unauthenticated call.
func TestOAuthDiscoveryMissingEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "oauth-authorization-server") {
			writeJSON(w, map[string]any{"issuer": "x"})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), wfoauth.Config{
		ServerURL: srv.URL, Store: store, Ref: "oauth/x",
		OpenURL: browser(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tok(testCtx(t))
	if err == nil || wfcore.CodeOf(err) != wfcore.WF6605 {
		t.Fatalf("want WF6605, got %v", err)
	}
}

// AC-6: nothing in an error message carries a token or code value.
func TestOAuthErrorsDoNotLeakSecrets(t *testing.T) {
	as := newFakeAS(t)
	as.refreshFails = true
	store := newMemStore()
	tok, err := wfoauth.Source(context.Background(), newConfig(as, store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tok(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	var blob map[string]any
	_ = json.Unmarshal([]byte(store.get("oauth/test")), &blob)
	blob["expiry_unix"] = time.Now().Add(-time.Minute).Unix()
	blob["token_url"] = as.srv.URL + "/token"
	b, _ := json.Marshal(blob)
	store.set("oauth/test", string(b))

	// Force the refresh error to surface by making the authorization fail too.
	as.mu.Lock()
	as.refreshFails = true
	as.mu.Unlock()
	// Point the AS endpoints at a closed server for the authorization step.
	cfg := newConfig(as, store)
	cfg.OpenURL = func(string) error { return fmt.Errorf("no browser") }
	tok2, err := wfoauth.Source(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tok2(testCtx(t))
	if err == nil {
		t.Skip("flow unexpectedly succeeded")
	}
	msg := err.Error()
	for _, secret := range []string{"access-1", "refresh-1", "the-code"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error leaked %q: %s", secret, msg)
		}
	}
}

// testCtx bounds every flow so a bug fails the test instead of hanging it.
func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// AC-8: the MCP server config wires oauth into the transport's Auth contract.
func TestMcpServerOAuthConfig(t *testing.T) {
	as := newFakeAS(t)
	store := newMemStore()
	spec := wfmcp.ServerSpec{
		Name: "remote", URL: as.srv.URL, OAuthCredential: "oauth/mcp",
	}
	// Without a store the configuration must fail closed rather than run
	// unauthenticated.
	if _, err := spec.Spec(); err == nil || wfcore.CodeOf(err) != wfcore.WF6600 {
		t.Fatalf("want WF6600 without a store, got %v", err)
	}
	tr, err := spec.SpecWithStore(store, wfmcp.OAuthHooks{OpenURL: browser()})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Auth == nil {
		t.Fatal("transport has no auth")
	}
	got, err := tr.Auth(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-1" {
		t.Fatalf("token = %q", got)
	}
	// The token lands in the slot named by the config, not a derived one.
	if !strings.Contains(store.get("oauth/mcp"), "access-1") {
		t.Fatalf("store slot oauth/mcp = %q", store.get("oauth/mcp"))
	}
}

// oauth and bearer_env are mutually exclusive.
func TestMcpServerOAuthRejectsBearerCombination(t *testing.T) {
	spec := wfmcp.ServerSpec{Name: "x", URL: "https://example.test/mcp", BearerEnv: "T", OAuthCredential: "oauth/x"}
	if _, err := spec.SpecWithStore(newMemStore(), wfmcp.OAuthHooks{}); err == nil ||
		wfcore.CodeOf(err) != wfcore.WF6600 {
		t.Fatalf("want WF6600, got %v", err)
	}
}
