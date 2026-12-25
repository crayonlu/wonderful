package wftestkit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfwirecheck"
)

// ProxyCapture is one request/response pair observed by a RecordingProxy.
type ProxyCapture struct {
	Index      int         `json:"index"`
	Method     string      `json:"method"`
	Path       string      `json:"path"`
	Headers    http.Header `json:"headers"`
	ReqBody    []byte      `json:"-"`
	RespStatus int         `json:"status"`
	RespBody   []byte      `json:"-"`
	Rejected   bool        `json:"rejected,omitempty"`
	StrictWhy  []string    `json:"strict_why,omitempty"`
}

// RecordingProxy is a real-socket MITM reverse proxy: clients talk HTTP+SSE
// to it, it forwards to upstream, and it records exact wire bytes both ways.
// With Strict=true it acts as a strict server oracle: requests violating
// OpenAI message/tool_call invariants are refused with HTTP 400 and never
// forwarded.
type RecordingProxy struct {
	srv      *httptest.Server
	upstream string
	strict   bool

	mu   sync.Mutex
	caps []ProxyCapture
}

// StartRecordingProxy starts a proxy in front of upstreamBaseURL.
func StartRecordingProxy(t testing.TB, upstreamBaseURL string, strict bool) *RecordingProxy {
	t.Helper()
	p := &RecordingProxy{upstream: strings.TrimRight(upstreamBaseURL, "/"), strict: strict}
	p.srv = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.srv.Close)
	return p
}

// BaseURL returns the proxy origin (configure provider base_url to BaseURL()+"/v1"
// or BaseURL() depending on provider convention).
func (p *RecordingProxy) BaseURL() string { return p.srv.URL }

// Captures returns a snapshot copy of captured pairs.
func (p *RecordingProxy) Captures() []ProxyCapture {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]ProxyCapture, len(p.caps))
	copy(out, p.caps)
	for i := range out {
		out[i].ReqBody = append([]byte(nil), out[i].ReqBody...)
		out[i].RespBody = append([]byte(nil), out[i].RespBody...)
	}
	return out
}

// RequireStrictClean fails t if strict mode rejected any request.
func (p *RecordingProxy) RequireStrictClean(t testing.TB) {
	t.Helper()
	var rejected []string
	for _, c := range p.Captures() {
		if c.Rejected {
			rejected = append(rejected, fmt.Sprintf("req %d: %s", c.Index, strings.Join(c.StrictWhy, "; ")))
		}
	}
	if len(rejected) > 0 {
		t.Fatalf("strict proxy rejected %d requests:\n%s", len(rejected), strings.Join(rejected, "\n"))
	}
}

// RequestBodies returns captured chat request bodies in arrival order.
func (p *RecordingProxy) RequestBodies() [][]byte {
	caps := p.Captures()
	var out [][]byte
	for _, c := range caps {
		if strings.Contains(c.Path, "chat/completions") || strings.Contains(c.Path, "/messages") {
			out = append(out, c.ReqBody)
		}
	}
	return out
}

// Save writes raw request/response files and a manifest.json to dir.
func (p *RecordingProxy) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	caps := p.Captures()
	for _, c := range caps {
		base := fmt.Sprintf("req-%03d", c.Index)
		if err := os.WriteFile(filepath.Join(dir, base+".req.json"), c.ReqBody, 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, base+".resp.txt"), c.RespBody, 0o600); err != nil {
			return err
		}
	}
	manifest, err := json.MarshalIndent(caps, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o600)
}

// PersistCaptures writes captures to dir when dir is non-empty, and also to
// $WF_CAPTURE_DIR/<sub> when WF_CAPTURE_DIR is set (used to save raw captures
// into a review scratch directory from committed tests).
func PersistCaptures(p *RecordingProxy, dir, sub string) {
	if dir != "" {
		_ = p.Save(dir)
	}
	if root := os.Getenv("WF_CAPTURE_DIR"); root != "" {
		_ = p.Save(filepath.Join(root, sub))
	}
}

func (p *RecordingProxy) handle(w http.ResponseWriter, r *http.Request) {
	reqBody, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "body read", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	c := ProxyCapture{
		Index: len(p.caps) + 1, Method: r.Method, Path: r.URL.RequestURI(),
		Headers: r.Header.Clone(), ReqBody: reqBody,
	}
	c.Headers.Del("Authorization")
	c.Headers.Del("X-Api-Key")
	p.caps = append(p.caps, c)
	idx := len(p.caps) - 1
	p.mu.Unlock()

	if p.strict && strings.Contains(r.URL.Path, "chat/completions") {
		if issues := wfwirecheck.OpenAIRequestIssues(reqBody); len(issues) > 0 {
			msg := strings.Join(issues, "; ")
			p.mu.Lock()
			p.caps[idx].Rejected = true
			p.caps[idx].StrictWhy = issues
			p.caps[idx].RespStatus = http.StatusBadRequest
			p.caps[idx].RespBody = []byte(msg)
			p.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"message": msg, "code": "strict_request_invalid"},
			})
			return
		}
	}

	target := p.upstream + r.URL.RequestURI()
	up, err := http.NewRequestWithContext(r.Context(), r.Method, target, bytes.NewReader(reqBody))
	if err != nil {
		http.Error(w, "proxy request", http.StatusBadGateway)
		return
	}
	up.Header = r.Header.Clone()
	// Strip per-hop framing headers so Go's transport computes them.
	up.Header.Del("Content-Length")
	up.Header.Del("Connection")
	up.Header.Del("Accept-Encoding")

	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	res, err := client.Do(up)
	if err != nil {
		p.mu.Lock()
		p.caps[idx].RespStatus = http.StatusBadGateway
		p.caps[idx].RespBody = []byte(err.Error())
		p.mu.Unlock()
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	for k, vs := range res.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	var sink bytes.Buffer
	buf := make([]byte, 8192)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			sink.Write(buf[:n])
			_, _ = w.Write(buf[:n])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	p.mu.Lock()
	p.caps[idx].RespStatus = res.StatusCode
	p.caps[idx].RespBody = sink.Bytes()
	p.mu.Unlock()
}
