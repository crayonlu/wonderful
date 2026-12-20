package wfweb_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfweb"
)

func localConfig() wfweb.Config {
	cfg := wfweb.DefaultConfig()
	cfg.AllowLocal = true
	cfg.Timeout = 2 * time.Second
	return cfg
}

func TestFetchHTMLToMarkdown(t *testing.T) {
	const page = `<html><head><title>Doc</title><style>.x{color:red}</style>
<script>alert(1)</script></head><body><!-- comment -->
<h1>Heading</h1><p>Hello <a href="https://example.com/x">link</a></p>
<noscript>nojs</noscript></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	}))
	defer srv.Close()

	f := wfweb.NewFetcher(localConfig())
	out, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != 200 {
		t.Fatalf("status = %d", out.Status)
	}
	for _, want := range []string{"Heading", "Hello", "link", "example.com/x"} {
		if !strings.Contains(out.Markdown, want) {
			t.Errorf("markdown missing %q:\n%s", want, out.Markdown)
		}
	}
	for _, bad := range []string{"alert(1)", ".x{color", "nojs", "comment"} {
		if strings.Contains(out.Markdown, bad) {
			t.Errorf("markdown kept noise %q:\n%s", bad, out.Markdown)
		}
	}
	if out.Truncated {
		t.Errorf("unexpected truncation")
	}
}

func TestFetchCacheHit(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "plain body")
	}))
	defer srv.Close()

	f := wfweb.NewFetcher(localConfig())
	first, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if first.FromCache {
		t.Fatal("first fetch should not be cached")
	}
	second, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !second.FromCache {
		t.Fatal("second fetch should hit cache")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("handler hits = %d, want 1", got)
	}
	if second.Markdown != "plain body" {
		t.Fatalf("markdown = %q", second.Markdown)
	}
}

func TestFetchTruncates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, strings.Repeat("abcdefghij", 10))
	}))
	defer srv.Close()

	cfg := localConfig()
	cfg.MaxMarkdownLength = 25
	f := wfweb.NewFetcher(cfg)
	max := 10
	out, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL, MaxChars: &max})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated {
		t.Fatal("expected truncation")
	}
	if !strings.HasSuffix(out.Markdown, "[truncated]") {
		t.Fatalf("markdown = %q", out.Markdown)
	}
	body := strings.TrimSuffix(out.Markdown, "\n\n[truncated]")
	if len([]rune(body)) != 10 {
		t.Fatalf("kept %d runes, want 10", len([]rune(body)))
	}
}

func TestFetchCacheTTL(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "body")
	}))
	defer srv.Close()

	cfg := localConfig()
	cfg.CacheTTL = 40 * time.Millisecond
	f := wfweb.NewFetcher(cfg)
	if _, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	second, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if second.FromCache {
		t.Fatal("expired entry must not be served")
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
}

func TestFetchCacheLRUBound(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, r.URL.Path)
	}))
	defer srv.Close()

	cfg := localConfig()
	cfg.MaxCacheEntries = 1
	f := wfweb.NewFetcher(cfg)
	if _, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL + "/a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL + "/b"}); err != nil {
		t.Fatal(err)
	}
	again, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL + "/a"})
	if err != nil {
		t.Fatal(err)
	}
	if again.FromCache {
		t.Fatal("oldest entry should have been evicted")
	}
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3", hits.Load())
	}
}

func TestFetchResponseTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, strings.Repeat("x", 200))
	}))
	defer srv.Close()

	cfg := localConfig()
	cfg.MaxContentLength = 32
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if wfcore.CodeOf(err) != wfcore.WF3803 {
		t.Fatalf("err = %v, want WF3803", err)
	}
}

func TestFetchTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "late")
	}))
	defer srv.Close()

	cfg := localConfig()
	cfg.Timeout = 60 * time.Millisecond
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if wfcore.CodeOf(err) != wfcore.WF3805 {
		t.Fatalf("err = %v, want WF3805", err)
	}
}

func TestFetchRedirectLoop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	defer srv.Close()

	cfg := localConfig()
	cfg.MaxRedirects = 3
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL + "/loop"})
	if wfcore.CodeOf(err) != wfcore.WF3804 {
		t.Fatalf("err = %v, want WF3804", err)
	}
}

func TestFetchCrossHostRedirectIsNotFollowed(t *testing.T) {
	var finalHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/final" {
			finalHits.Add(1)
			fmt.Fprint(w, "should not happen")
			return
		}
		target := "http://localhost:" + strings.TrimPrefix(srvURL(r), "http://127.0.0.1:")
		http.Redirect(w, r, target+"/final", http.StatusFound)
	}))
	defer srv.Close()

	cfg := localConfig()
	f := wfweb.NewFetcher(cfg)
	out, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL + "/start"})
	if err != nil {
		t.Fatal(err)
	}
	if out.RedirectNotice == nil {
		t.Fatalf("expected redirect notice, out=%+v", out)
	}
	if !strings.Contains(*out.RedirectNotice, "/final") {
		t.Fatalf("notice = %q", *out.RedirectNotice)
	}
	if finalHits.Load() != 0 {
		t.Fatal("cross-host redirect must not be followed")
	}
}

func srvURL(r *http.Request) string { return "http://" + r.Host }

func TestFetchSameHostRedirectFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/final" {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "final body")
			return
		}
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	defer srv.Close()

	f := wfweb.NewFetcher(localConfig())
	out, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL + "/start"})
	if err != nil {
		t.Fatal(err)
	}
	if out.RedirectNotice != nil || out.Markdown != "final body" {
		t.Fatalf("out = %+v", out)
	}
	if !strings.HasSuffix(out.FinalURL, "/final") {
		t.Fatalf("final_url = %q", out.FinalURL)
	}
}

func TestFetchAllowedDomains(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	cfg := localConfig()
	cfg.AllowedDomains = []string{"example.com"}
	f := wfweb.NewFetcher(cfg)
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if wfcore.CodeOf(err) != wfcore.WF3802 {
		t.Fatalf("err = %v, want WF3802", err)
	}
}

func TestFetchUnsupportedContentType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write([]byte{0x00, 0x01, 0x02})
	}))
	defer srv.Close()

	f := wfweb.NewFetcher(localConfig())
	_, err := f.Fetch(context.Background(), wfweb.FetchReq{URL: srv.URL})
	if wfcore.CodeOf(err) != wfcore.WF3811 {
		t.Fatalf("err = %v, want WF3811", err)
	}
}
