package wfweb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// SearchService owns the configured providers and picks one per call.
type SearchService struct {
	providers map[string]*HTTPProvider
	def       string
}

// NewSearchService builds providers from config. A credential store may be nil
// when no provider uses a credential ref.
func NewSearchService(cfg SearchConfig, store func() wfcore.CredentialStore) *SearchService {
	s := &SearchService{providers: map[string]*HTTPProvider{}, def: cfg.Default}
	for name, spec := range cfg.Providers {
		s.providers[name] = newHTTPProvider(spec, store)
	}
	return s
}

// Names returns the configured provider names.
func (s *SearchService) Names() []string {
	out := make([]string, 0, len(s.providers))
	for n := range s.providers {
		out = append(out, n)
	}
	return out
}

// Search runs one normalized query against the requested (or default) provider.
func (s *SearchService) Search(ctx context.Context, provider string, q wfcore.SearchQuery) (wfcore.SearchResponse, error) {
	if len(s.providers) == 0 {
		return wfcore.SearchResponse{}, webErr(wfcore.WF3807, "provider_not_configured",
			"no web search provider is configured", "add [plugins.options.tool.web.search.providers.<name>]")
	}
	name := provider
	if name == "" {
		name = s.def
	}
	if name == "" && len(s.providers) == 1 {
		for n := range s.providers {
			name = n
		}
	}
	if name == "" {
		return wfcore.SearchResponse{}, webErr(wfcore.WF3807, "provider_required",
			"several search providers are configured; pass provider", "")
	}
	p, ok := s.providers[name]
	if !ok {
		return wfcore.SearchResponse{}, webErr(wfcore.WF3807, "unknown_provider",
			fmt.Sprintf("search provider %q is not configured", name), "")
	}
	return p.Search(ctx, q)
}

// HTTPProvider is the single generic adapter: every vendor difference is data
// in SearchProviderSpec, never code.
type HTTPProvider struct {
	spec    SearchProviderSpec
	storeFn func() wfcore.CredentialStore
	client  *http.Client
}

func newHTTPProvider(spec SearchProviderSpec, store func() wfcore.CredentialStore) *HTTPProvider {
	dial := policyDialer{policy: AddressPolicy{AllowLocal: spec.AllowLocal}}
	tr := &http.Transport{
		DialContext:           dial.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: spec.Timeout,
		ForceAttemptHTTP2:     true,
	}
	return &HTTPProvider{
		spec:    spec,
		storeFn: store,
		client: &http.Client{
			Transport: tr,
			Timeout:   spec.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Name implements wfcore.SearchProvider.
func (p *HTTPProvider) Name() string { return p.spec.Name }

// Search implements wfcore.SearchProvider.
func (p *HTTPProvider) Search(ctx context.Context, q wfcore.SearchQuery) (wfcore.SearchResponse, error) {
	if strings.TrimSpace(q.Query) == "" {
		return wfcore.SearchResponse{}, webErr(wfcore.WF3812, "invalid_query", "query is required", "")
	}
	max := p.spec.MaxResults
	if q.MaxResults > 0 && q.MaxResults < max {
		max = q.MaxResults
	}
	secret, err := p.resolveSecret(ctx)
	if err != nil {
		return wfcore.SearchResponse{}, err
	}
	req, err := p.buildRequest(ctx, q, max, secret)
	if err != nil {
		return wfcore.SearchResponse{}, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return wfcore.SearchResponse{}, webErr(wfcore.WF3805, "timeout", err.Error(), "")
		}
		return wfcore.SearchResponse{}, transportErr(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return wfcore.SearchResponse{}, transportErr(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return wfcore.SearchResponse{}, webErr(wfcore.WF3809, "provider_http_error",
			fmt.Sprintf("%s returned HTTP %d: %s", p.spec.Name, resp.StatusCode, snippet(body)), "")
	}
	return p.decode(body, q, max)
}

func (p *HTTPProvider) resolveSecret(ctx context.Context) (string, error) {
	spec := p.spec
	if spec.Credential == "" && spec.APIKeyEnv == "" {
		return "", nil
	}
	if spec.Credential != "" {
		var store wfcore.CredentialStore
		if p.storeFn != nil {
			store = p.storeFn()
		}
		if store == nil {
			return "", &wfcore.WFError{Code: wfcore.WF6300, Op: "credential_store_missing",
				Msg:  fmt.Sprintf("search provider %q needs a CredentialStore", spec.Name),
				Hint: "enable credentials.file"}
		}
		h, err := store.Resolve(ctx, spec.Credential)
		if err != nil {
			return "", err
		}
		return h.Reveal(), nil
	}
	v := os.Getenv(spec.APIKeyEnv)
	if v == "" {
		return "", webErr(wfcore.WF3807, "credential_missing",
			fmt.Sprintf("environment variable %s is empty", spec.APIKeyEnv), "")
	}
	return v, nil
}

func (p *HTTPProvider) buildRequest(ctx context.Context, q wfcore.SearchQuery, max int, secret string) (*http.Request, error) {
	spec := p.spec
	endpoint, err := url.Parse(spec.Endpoint)
	if err != nil {
		return nil, configErr("search provider %q: bad endpoint: %v", spec.Name, err)
	}
	var body io.Reader
	contentType := ""
	values := url.Values{}
	payload := map[string]any{}

	switch spec.Mode {
	case "query":
		vals := endpoint.Query()
		for k, v := range spec.Static {
			vals.Set(k, v)
		}
		vals.Set(spec.QueryField, q.Query)
		if spec.LimitField != "" {
			vals.Set(spec.LimitField, strconv.Itoa(max))
		}
		if spec.DomainsField != "" && len(q.AllowedDomains) > 0 {
			vals.Set(spec.DomainsField, strings.Join(q.AllowedDomains, ","))
		}
		if spec.AuthIn == "query" {
			vals.Set(spec.AuthName, secret)
		}
		endpoint.RawQuery = vals.Encode()
	case "json", "form":
		for k, v := range spec.Static {
			values.Set(k, v)
			payload[k] = v
		}
		values.Set(spec.QueryField, q.Query)
		payload[spec.QueryField] = q.Query
		if spec.LimitField != "" {
			values.Set(spec.LimitField, strconv.Itoa(max))
			payload[spec.LimitField] = max
		}
		if spec.DomainsField != "" && len(q.AllowedDomains) > 0 {
			values.Set(spec.DomainsField, strings.Join(q.AllowedDomains, ","))
			payload[spec.DomainsField] = q.AllowedDomains
		}
		if spec.AuthIn == "body" {
			values.Set(spec.AuthName, secret)
			payload[spec.AuthName] = secret
		}
		if spec.Mode == "json" {
			b, err := json.Marshal(payload)
			if err != nil {
				return nil, configErr("search provider %q: encode body: %v", spec.Name, err)
			}
			body = bytes.NewReader(b)
			contentType = "application/json"
		} else {
			body = strings.NewReader(values.Encode())
			contentType = "application/x-www-form-urlencoded"
		}
	default:
		return nil, configErr("search provider %q: unsupported mode %q", spec.Name, spec.Mode)
	}

	method := spec.Method
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return nil, configErr("search provider %q: build request: %v", spec.Name, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "wonderful")
	switch spec.AuthIn {
	case "header":
		req.Header.Set(spec.AuthName, secret)
	case "bearer":
		name := spec.AuthName
		if name == "" {
			name = "Authorization"
		}
		prefix := spec.AuthPrefix
		if prefix == "" {
			prefix = "Bearer "
		}
		req.Header.Set(name, prefix+secret)
	}
	return req, nil
}

func (p *HTTPProvider) decode(body []byte, q wfcore.SearchQuery, max int) (wfcore.SearchResponse, error) {
	if !gjson.ValidBytes(body) {
		return wfcore.SearchResponse{}, webErr(wfcore.WF3808, "provider_response_invalid",
			fmt.Sprintf("%s returned non-JSON body", p.spec.Name), "")
	}
	out := wfcore.SearchResponse{Provider: p.spec.Name}
	if p.spec.AnswerPath != "" {
		out.Answer = strings.TrimSpace(gjson.GetBytes(body, p.spec.AnswerPath).String())
	}
	arr := gjson.GetBytes(body, p.spec.ResultsPath)
	if !arr.Exists() || !arr.IsArray() {
		return wfcore.SearchResponse{}, webErr(wfcore.WF3808, "provider_response_invalid",
			fmt.Sprintf("%s response has no array at %q", p.spec.Name, p.spec.ResultsPath), "")
	}
	items := arr.Array()
	for _, item := range items {
		hit := wfcore.SearchHit{
			Title:   firstString(item, p.spec.TitlePath),
			URL:     firstString(item, p.spec.URLPath),
			Snippet: firstString(item, p.spec.SnippetPath),
		}
		if hit.URL == "" {
			continue
		}
		if len(q.AllowedDomains) > 0 && !urlAllowed(hit.URL, q.AllowedDomains) {
			continue
		}
		if len(out.Hits) >= max {
			out.Truncated = true
			break
		}
		out.Hits = append(out.Hits, hit)
	}
	return out, nil
}

func firstString(v gjson.Result, paths []string) string {
	for _, p := range paths {
		if s := strings.TrimSpace(v.Get(p).String()); s != "" {
			return s
		}
	}
	return ""
}

func urlAllowed(raw string, allowed []string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return domainAllowed(strings.ToLower(u.Hostname()), allowed)
}

func snippet(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
