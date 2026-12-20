package wfweb_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfweb"
)

func loadService(t *testing.T, body string) (*wfweb.SearchService, *wfweb.Config) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := wfweb.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return wfweb.NewSearchService(cfg.Search, func() wfcore.CredentialStore { return nil }), cfg
}

func TestSearchProviderShapes(t *testing.T) {
	cases := []struct {
		name     string
		block    func(endpoint string) string
		response string
	}{
		{
			name: "tavily",
			block: func(endpoint string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "POST"
request.mode = "json"
request.query_field = "query"
request.limit_field = "max_results"
results_path = "results"
snippet_path = "content"
answer_path = "answer"
`, endpoint)
			},
			response: `{"answer":"direct","results":[{"title":"T","url":"https://a.example/1","content":"C"}]}`,
		},
		{
			name: "brave",
			block: func(endpoint string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
request.query_field = "q"
results_path = "web.results"
snippet_path = "description"
`, endpoint)
			},
			response: `{"web":{"results":[{"title":"T","url":"https://a.example/1","description":"C"}]}}`,
		},
		{
			name: "exa",
			block: func(endpoint string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "POST"
request.mode = "json"
request.query_field = "query"
request.limit_field = "numResults"
results_path = "results"
snippet_path = ["text", "summary"]
`, endpoint)
			},
			response: `{"results":[{"title":"T","url":"https://a.example/1","text":"C"}]}`,
		},
		{
			name: "serpapi",
			block: func(endpoint string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
request.query_field = "q"
request.static = { engine = "google" }
results_path = "organic_results"
url_path = "link"
snippet_path = "snippet"
`, endpoint)
			},
			response: `{"organic_results":[{"title":"T","link":"https://a.example/1","snippet":"C"}]}`,
		},
		{
			name: "bing",
			block: func(endpoint string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
request.query_field = "q"
results_path = "webPages.value"
title_path = "name"
snippet_path = "snippet"
`, endpoint)
			},
			response: `{"webPages":{"value":[{"name":"T","url":"https://a.example/1","snippet":"C"}]}}`,
		},
		{
			name: "searxng",
			block: func(endpoint string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
request.query_field = "q"
results_path = "results"
snippet_path = "content"
`, endpoint)
			},
			response: `{"results":[{"title":"T","url":"https://a.example/1","content":"C"}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotQuery = r.URL.Query().Get("q") + r.URL.Query().Get("query")
				if r.Method == http.MethodPost {
					b, _ := io.ReadAll(r.Body)
					gotQuery += string(b)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()

			svc, _ := loadService(t, tc.block(srv.URL))
			resp, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "hello", MaxResults: 5})
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.Hits) != 1 {
				t.Fatalf("hits = %+v", resp.Hits)
			}
			hit := resp.Hits[0]
			if hit.Title != "T" || hit.URL != "https://a.example/1" || hit.Snippet != "C" {
				t.Fatalf("hit = %+v", hit)
			}
			if !strings.Contains(gotQuery, "hello") {
				t.Fatalf("query not sent: %q", gotQuery)
			}
			if tc.name == "tavily" && resp.Answer != "direct" {
				t.Fatalf("answer = %q", resp.Answer)
			}
		})
	}
}

func TestSearchAuthLocations(t *testing.T) {
	const secret = "s3cret"
	cases := []struct {
		name  string
		block func(string) string
		check func(*http.Request) bool
	}{
		{
			name: "header",
			block: func(u string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
auth.in = "header"
auth.name = "X-Subscription-Token"
auth.api_key_env = "WF_TEST_SEARCH_KEY"
`, u)
			},
			check: func(r *http.Request) bool { return r.Header.Get("X-Subscription-Token") == secret },
		},
		{
			name: "bearer",
			block: func(u string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
auth.in = "bearer"
auth.api_key_env = "WF_TEST_SEARCH_KEY"
`, u)
			},
			check: func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer "+secret },
		},
		{
			name: "query",
			block: func(u string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
auth.in = "query"
auth.name = "api_key"
auth.api_key_env = "WF_TEST_SEARCH_KEY"
`, u)
			},
			check: func(r *http.Request) bool { return r.URL.Query().Get("api_key") == secret },
		},
		{
			name: "body",
			block: func(u string) string {
				return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "POST"
request.mode = "json"
auth.in = "body"
auth.name = "api_key"
auth.api_key_env = "WF_TEST_SEARCH_KEY"
`, u)
			},
			check: func(r *http.Request) bool {
				b, _ := io.ReadAll(r.Body)
				var m map[string]any
				return json.Unmarshal(b, &m) == nil && m["api_key"] == secret
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WF_TEST_SEARCH_KEY", secret)
			ok := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ok = tc.check(r)
				fmt.Fprint(w, `{"results":[{"title":"T","url":"https://a.example/1","snippet":"C"}]}`)
			}))
			defer srv.Close()

			svc, _ := loadService(t, tc.block(srv.URL))
			if _, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "q"}); err != nil {
				t.Fatal(err)
			}
			if !ok {
				t.Fatalf("auth not applied for %s", tc.name)
			}
		})
	}
}

func TestSearchErrors(t *testing.T) {
	newSrv := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}))
	}

	t.Run("malformed_json", func(t *testing.T) {
		srv := newSrv(200, "not json")
		defer srv.Close()
		svc, _ := loadService(t, providerConfig(srv.URL))
		_, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "q"})
		if wfcore.CodeOf(err) != wfcore.WF3808 {
			t.Fatalf("err = %v, want WF3808", err)
		}
	})

	t.Run("missing_results_path", func(t *testing.T) {
		srv := newSrv(200, `{"nope":[]}`)
		defer srv.Close()
		svc, _ := loadService(t, providerConfig(srv.URL))
		_, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "q"})
		if wfcore.CodeOf(err) != wfcore.WF3808 {
			t.Fatalf("err = %v, want WF3808", err)
		}
	})

	t.Run("http_error", func(t *testing.T) {
		srv := newSrv(500, "boom")
		defer srv.Close()
		svc, _ := loadService(t, providerConfig(srv.URL))
		_, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "q"})
		if wfcore.CodeOf(err) != wfcore.WF3809 {
			t.Fatalf("err = %v, want WF3809", err)
		}
	})

	t.Run("no_provider", func(t *testing.T) {
		svc := wfweb.NewSearchService(wfweb.SearchConfig{}, nil)
		_, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "q"})
		if wfcore.CodeOf(err) != wfcore.WF3807 {
			t.Fatalf("err = %v, want WF3807", err)
		}
	})

	t.Run("literal_secret_rejected", func(t *testing.T) {
		body := `[plugins.options.tool.web.search.providers.p]
endpoint = "https://example.com/search"
auth.in = "header"
auth.name = "X-Key"
auth.api_key = "literal"
`
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := wfweb.LoadConfig(path)
		if wfcore.CodeOf(err) != wfcore.WF6303 {
			t.Fatalf("err = %v, want WF6303", err)
		}
	})
}

func providerConfig(endpoint string) string {
	return fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
`, endpoint)
}

func TestSearchDomainFilter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[
			{"title":"keep","url":"https://docs.example.com/a","snippet":"C"},
			{"title":"drop","url":"https://evil.test/b","snippet":"C"}
		]}`)
	}))
	defer srv.Close()

	svc, _ := loadService(t, providerConfig(srv.URL))
	resp, err := svc.Search(context.Background(), "", wfcore.SearchQuery{
		Query: "q", AllowedDomains: []string{"example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) != 1 || resp.Hits[0].Title != "keep" {
		t.Fatalf("hits = %+v", resp.Hits)
	}
}

func TestSearchMaxResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[
			{"title":"a","url":"https://a.example/1","snippet":"C"},
			{"title":"b","url":"https://a.example/2","snippet":"C"},
			{"title":"c","url":"https://a.example/3","snippet":"C"}
		]}`)
	}))
	defer srv.Close()

	svc, _ := loadService(t, providerConfig(srv.URL))
	resp, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "q", MaxResults: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) != 2 || !resp.Truncated {
		t.Fatalf("hits=%d truncated=%v", len(resp.Hits), resp.Truncated)
	}
}

type fakeStore struct{ secret string }

func (s fakeStore) Resolve(_ context.Context, ref wfcore.CredentialRef) (*wfcore.SecretHandle, error) {
	return wfcore.NewSecretHandle(ref, s.secret), nil
}
func (fakeStore) Refresh(context.Context) error { return nil }

func TestSearchCredentialStore(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Key")
		fmt.Fprint(w, `{"results":[]}`)
	}))
	defer srv.Close()

	body := fmt.Sprintf(`[plugins.options.tool.web.search.providers.p]
endpoint = %q
allow_local = true
method = "GET"
request.mode = "query"
auth.in = "header"
auth.name = "X-Key"
auth.credential = "search/main"
`, srv.URL)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := wfweb.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	svc := wfweb.NewSearchService(cfg.Search, func() wfcore.CredentialStore {
		return fakeStore{secret: "from-store"}
	})
	if _, err := svc.Search(context.Background(), "", wfcore.SearchQuery{Query: "q"}); err != nil {
		t.Fatal(err)
	}
	if got != "from-store" {
		t.Fatalf("header = %q", got)
	}
}

func TestSearchConfigValidation(t *testing.T) {
	cases := map[string]string{
		"bad_ssrf": `[plugins.options.tool.web]
ssrf_policy = "open"
`,
		"bad_mode": `[plugins.options.tool.web.search.providers.p]
endpoint = "https://example.com"
request.mode = "xml"
`,
		"bad_auth": `[plugins.options.tool.web.search.providers.p]
endpoint = "https://example.com"
auth.in = "cookie"
auth.name = "x"
`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := wfweb.LoadConfig(path); wfcore.CodeOf(err) != wfcore.WF1006 {
				t.Fatalf("err = %v, want WF1006", err)
			}
		})
	}
}
