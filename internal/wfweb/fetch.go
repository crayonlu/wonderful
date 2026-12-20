package wfweb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	md "github.com/JohannesKaufmann/html-to-markdown/v2"
	lru "github.com/hashicorp/golang-lru/v2/expirable"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// FetchReq is the model-facing input of web_fetch.
type FetchReq struct {
	URL      string `json:"url"`
	MaxChars *int   `json:"max_chars,omitempty"`
}

// FetchOut is the structured result of web_fetch.
type FetchOut struct {
	FinalURL       string  `json:"final_url"`
	Status         int     `json:"status"`
	ContentType    string  `json:"content_type"`
	Markdown       string  `json:"markdown"`
	Truncated      bool    `json:"truncated"`
	Bytes          int     `json:"bytes"`
	FromCache      bool    `json:"from_cache"`
	RedirectNotice *string `json:"redirect_notice,omitempty"`
}

// Fetcher performs SSRF-guarded, size-limited, cached fetches.
type Fetcher struct {
	cfg    Config
	client *http.Client
	cache  *lru.LRU[string, FetchOut]
}

// NewFetcher builds a Fetcher from config.
func NewFetcher(cfg Config) *Fetcher {
	dial := policyDialer{policy: AddressPolicy{AllowLocal: cfg.AllowLocal}}
	tr := &http.Transport{
		DialContext:           dial.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: cfg.Timeout,
		MaxIdleConnsPerHost:   4,
		ForceAttemptHTTP2:     true,
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   cfg.Timeout,
		// Redirects are followed manually so every hop is re-validated and a
		// cross-host hop can be surfaced to the model instead of followed.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	cache := lru.NewLRU[string, FetchOut](cfg.MaxCacheEntries, nil, cfg.CacheTTL)
	return &Fetcher{cfg: cfg, client: client, cache: cache}
}

// Fetch retrieves url and returns clean markdown.
func (f *Fetcher) Fetch(ctx context.Context, req FetchReq) (FetchOut, error) {
	raw := strings.TrimSpace(req.URL)
	if raw == "" {
		return FetchOut{}, webErr(wfcore.WF3801, "invalid_url", "url is required", "")
	}
	if len(raw) > f.cfg.MaxURLLength {
		return FetchOut{}, webErr(wfcore.WF3801, "invalid_url",
			fmt.Sprintf("url exceeds %d characters", f.cfg.MaxURLLength), "")
	}
	if cached, ok := f.cache.Get(raw); ok {
		cached.FromCache = true
		cached.Markdown, cached.Truncated = truncate(cached.Markdown, f.limit(req.MaxChars))
		return cached, nil
	}

	ctx, cancel := context.WithTimeout(ctx, f.cfg.Timeout)
	defer cancel()

	cur, err := f.prepareURL(raw)
	if err != nil {
		return FetchOut{}, err
	}
	for hop := 0; ; hop++ {
		if hop > f.cfg.MaxRedirects {
			return FetchOut{}, webErr(wfcore.WF3804, "too_many_redirects",
				fmt.Sprintf("more than %d redirects", f.cfg.MaxRedirects), "")
		}
		if err := f.validateURL(ctx, cur); err != nil {
			return FetchOut{}, err
		}
		out, next, err := f.do(ctx, cur)
		if err != nil {
			return FetchOut{}, err
		}
		if next == nil {
			if out.Status >= 200 && out.Status < 300 {
				f.cache.Add(raw, out)
			}
			out.Markdown, out.Truncated = truncate(out.Markdown, f.limit(req.MaxChars))
			return out, nil
		}
		if !sameHost(cur, next) {
			notice := next.String()
			out.RedirectNotice = &notice
			out.Markdown = fmt.Sprintf("Cross-host redirect to %s was not followed. Call web_fetch with that URL if it is the intended target.", notice)
			return out, nil
		}
		cur = next
	}
}

func (f *Fetcher) limit(maxChars *int) int {
	limit := f.cfg.MaxMarkdownLength
	if maxChars != nil && *maxChars > 0 && *maxChars < limit {
		limit = *maxChars
	}
	return limit
}

func (f *Fetcher) prepareURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, webErr(wfcore.WF3801, "invalid_url", err.Error(), "")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, webErr(wfcore.WF3806, "unsupported_scheme",
			fmt.Sprintf("scheme %q is not http/https", u.Scheme), "")
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, webErr(wfcore.WF3801, "invalid_url", "url has no host", "")
	}
	if u.User != nil {
		return nil, webErr(wfcore.WF3801, "invalid_url", "url must not contain credentials", "")
	}
	// Plain http is upgraded unless the caller deliberately targets local.
	if u.Scheme == "http" && !f.cfg.AllowLocal {
		u.Scheme = "https"
	}
	return u, nil
}

func (f *Fetcher) validateURL(ctx context.Context, u *url.URL) error {
	if len(u.String()) > f.cfg.MaxURLLength {
		return webErr(wfcore.WF3801, "invalid_url",
			fmt.Sprintf("url exceeds %d characters", f.cfg.MaxURLLength), "")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return webErr(wfcore.WF3806, "unsupported_scheme",
			fmt.Sprintf("redirect to scheme %q is not allowed", u.Scheme), "")
	}
	if u.Scheme == "http" && !f.cfg.AllowLocal {
		u.Scheme = "https"
	}
	host := strings.ToLower(u.Hostname())
	if len(f.cfg.AllowedDomains) > 0 && !domainAllowed(host, f.cfg.AllowedDomains) {
		return webErr(wfcore.WF3802, "domain_not_allowed",
			fmt.Sprintf("host %q is not in allowed_domains", host), "")
	}
	return AddressPolicy{AllowLocal: f.cfg.AllowLocal}.validateHost(ctx, host)
}

func (f *Fetcher) do(ctx context.Context, u *url.URL) (FetchOut, *url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return FetchOut{}, nil, webErr(wfcore.WF3801, "invalid_url", err.Error(), "")
	}
	req.Header.Set("User-Agent", f.cfg.UserAgent)
	req.Header.Set("Accept", "text/markdown, text/html;q=0.9, text/plain;q=0.8, */*;q=0.1")

	resp, err := f.client.Do(req)
	if err != nil {
		return FetchOut{}, nil, transportErr(err)
	}
	defer resp.Body.Close()

	out := FetchOut{FinalURL: u.String(), Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type")}
	if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode < 400 && loc != "" {
		next, err := u.Parse(loc)
		if err != nil {
			return FetchOut{}, nil, webErr(wfcore.WF3801, "invalid_redirect",
				fmt.Sprintf("bad Location %q: %v", loc, err), "")
		}
		return out, next, nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, f.cfg.MaxContentLength+1))
	if err != nil {
		return FetchOut{}, nil, transportErr(err)
	}
	if int64(len(body)) > f.cfg.MaxContentLength {
		return FetchOut{}, nil, webErr(wfcore.WF3803, "response_too_large",
			fmt.Sprintf("response exceeds %d bytes", f.cfg.MaxContentLength), "")
	}
	out.Bytes = len(body)

	if err := f.render(&out, body, resp.Header.Get("Content-Type")); err != nil {
		return FetchOut{}, nil, err
	}
	return out, nil, nil
}

func (f *Fetcher) render(out *FetchOut, body []byte, contentType string) error {
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "text/html"), strings.Contains(ct, "application/xhtml"):
		text, err := decodeCharset(body, contentType)
		if err != nil {
			return webErr(wfcore.WF3811, "decode_failed", err.Error(), "")
		}
		cleaned, err := stripNoise(text)
		if err != nil {
			return webErr(wfcore.WF3811, "html_parse_failed", err.Error(), "")
		}
		markdown, err := md.ConvertString(cleaned)
		if err != nil {
			return webErr(wfcore.WF3811, "html_convert_failed", err.Error(), "")
		}
		out.Markdown = strings.TrimSpace(markdown)
	case strings.Contains(ct, "text/markdown"), strings.Contains(ct, "text/plain"),
		strings.Contains(ct, "application/json"), strings.Contains(ct, "application/xml"),
		strings.Contains(ct, "text/xml"), ct == "":
		out.Markdown = strings.TrimSpace(string(body))
	default:
		return webErr(wfcore.WF3811, "unsupported_content_type",
			fmt.Sprintf("content type %q is not text", contentType), "")
	}
	return nil
}

func decodeCharset(body []byte, contentType string) (string, error) {
	r, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

var noiseElements = map[string]bool{
	"script": true, "style": true, "noscript": true, "iframe": true,
	"svg": true, "canvas": true, "template": true,
}

func stripNoise(raw string) (string, error) {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return "", err
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			switch {
			case c.Type == html.CommentNode:
				n.RemoveChild(c)
			case c.Type == html.ElementNode && noiseElements[c.Data]:
				n.RemoveChild(c)
			default:
				walk(c)
			}
			c = next
		}
	}
	walk(doc)
	var buf bytes.Buffer
	if err := html.Render(&buf, doc); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func truncate(s string, max int) (string, bool) {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s, false
	}
	r := []rune(s)
	return string(r[:max]) + "\n\n[truncated]", true
}

func transportErr(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return webErr(wfcore.WF3805, "timeout", err.Error(), "")
	}
	if errors.Is(err, context.Canceled) {
		return webErr(wfcore.WF3810, "canceled", err.Error(), "")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return webErr(wfcore.WF3805, "timeout", err.Error(), "")
	}
	var wf *wfcore.WFError
	if errors.As(err, &wf) {
		return wf
	}
	return webErr(wfcore.WF3810, "fetch_failed", err.Error(), "")
}

func sameHost(a, b *url.URL) bool {
	return strings.EqualFold(a.Hostname(), b.Hostname())
}

func domainAllowed(host string, allowed []string) bool {
	for _, d := range allowed {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}
