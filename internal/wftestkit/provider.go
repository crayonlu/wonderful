// Package wftestkit is the dev-only test harness for wonderful (issue 0901):
// a scripted fake provider that speaks both OpenAI chat-completions and
// Anthropic Messages SSE, a strict gateway that rejects bad requests, a real
// binary runner with a PTY variant, and replay fixture comparison.
//
// Nothing here is linked into the product binary.
package wftestkit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Step is one scripted HTTP response. A nil Step field is unset; the script
// falls through to the next step after one request.
type Step struct {
	// Fixture is a raw SSE body. Mutually exclusive with Status/Body.
	Fixture *string
	Status  int
	Headers map[string]string
	Body    *string
	// CutAfterBytes writes this many body bytes and then aborts the
	// connection, simulating a stream that dies mid-frame.
	CutAfterBytes *int
	// ChunkDelayMS pauses between SSE events (payload split on a blank line).
	ChunkDelayMS *int
	// RepeatLast serves this step for every request after the queue drains.
	RepeatLast bool
	// MatchSystem, when non-empty, routes requests whose system prompt contains
	// this substring to this step regardless of FIFO position (e.g. summarizer
	// calls vs main-loop calls). Without RepeatLast it is consumed once.
	MatchSystem string
}

// TextStep is a convenience for a 200 SSE response.
func TextStep(sse string) Step { return Step{Fixture: &sse} }

// StatusStep is a convenience for a non-200 response.
func StatusStep(code int, body string) Step { return Step{Status: code, Body: &body} }

// Recorded is one request the fake provider received.
type Recorded struct {
	Wire   Wire
	Method string
	Path   string
	Header http.Header
	Body   []byte
	At     time.Time
}

// Wire identifies the line format of a recorded request.
type Wire string

const (
	WireOpenAI    Wire = "openai"
	WireAnthropic Wire = "anthropic"
)

// FakeProvider is a loopback HTTP server that serves a scripted response queue.
type FakeProvider struct {
	srv *httptest.Server

	mu        sync.Mutex
	steps     []Step
	used      map[int]bool
	idx       int
	reqs      []Recorded
	lastRoute Step
	hasRoute  bool
}

// StartFakeProvider starts the server. It stops when the test ends.
func StartFakeProvider(t testing.TB, steps ...Step) *FakeProvider {
	t.Helper()
	p := &FakeProvider{steps: steps}
	p.srv = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.srv.Close)
	return p
}

// BaseURL is the loopback origin to configure as a provider base URL.
func (p *FakeProvider) BaseURL() string { return p.srv.URL }

// Close stops the server early.
func (p *FakeProvider) Close() { p.srv.Close() }

// Hits is the number of requests served.
func (p *FakeProvider) Hits() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.reqs)
}

// Requests returns a copy of the recorded requests in arrival order.
func (p *FakeProvider) Requests() []Recorded {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Recorded, len(p.reqs))
	copy(out, p.reqs)
	return out
}

// Bodies returns the raw request bodies in arrival order.
func (p *FakeProvider) Bodies() []string {
	reqs := p.Requests()
	out := make([]string, len(reqs))
	for i, r := range reqs {
		out[i] = string(r.Body)
	}
	return out
}

func (p *FakeProvider) handle(w http.ResponseWriter, r *http.Request) {
	// Zero-config gateway discovery (0861) probes GET /v1/models before the
	// first turn. Answer it without consuming a scripted SSE step or recording
	// a provider request.
	if r.Method == http.MethodGet && (r.URL.Path == "/models" || r.URL.Path == "/v1/models") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	wire := WireOpenAI
	if strings.Contains(r.URL.Path, "messages") {
		wire = WireAnthropic
	}
	p.mu.Lock()
	p.reqs = append(p.reqs, Recorded{
		Wire: wire, Method: r.Method, Path: r.URL.Path,
		Header: r.Header.Clone(), Body: body, At: time.Now(),
	})
	step, ok := p.nextLocked(systemText(body))
	p.mu.Unlock()
	if !ok {
		http.Error(w, `{"error":{"message":"wftestkit: response script exhausted"}}`, http.StatusInternalServerError)
		return
	}
	p.serve(w, step)
}

func systemText(body []byte) string {
	var req struct {
		System   any `json:"system"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &req)
	var b strings.Builder
	if s, ok := req.System.(string); ok {
		b.WriteString(s)
	}
	for _, m := range req.Messages {
		if m.Role == "system" {
			b.Write(m.Content)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (p *FakeProvider) nextLocked(sys string) (Step, bool) {
	if p.used == nil {
		p.used = map[int]bool{}
	}
	// MatchSystem steps route independently of the FIFO queue.
	for i := 0; i < len(p.steps); i++ {
		s := p.steps[i]
		if s.MatchSystem != "" && strings.Contains(sys, s.MatchSystem) {
			if s.RepeatLast {
				p.lastRoute, p.hasRoute = s, true
				return s, true
			}
			if !p.used[i] {
				p.used[i] = true
				p.lastRoute, p.hasRoute = s, true
				return s, true
			}
		}
	}
	for p.idx < len(p.steps) && (p.used[p.idx] || p.steps[p.idx].MatchSystem != "") {
		p.idx++
	}
	if p.idx < len(p.steps) {
		s := p.steps[p.idx]
		p.used[p.idx] = true
		p.idx++
		return s, true
	}
	// Repeat last served FIFO step (or last routed step) when marked RepeatLast.
	if n := len(p.steps); n > 0 && p.steps[n-1].RepeatLast && p.steps[n-1].MatchSystem == "" {
		return p.steps[n-1], true
	}
	if p.hasRoute && p.lastRoute.RepeatLast {
		return p.lastRoute, true
	}
	return Step{}, false
}

func (p *FakeProvider) serve(w http.ResponseWriter, s Step) {
	for k, v := range s.Headers {
		w.Header().Set(k, v)
	}
	payload := ""
	if s.Fixture != nil {
		payload = *s.Fixture
		w.Header().Set("Content-Type", "text/event-stream")
	} else if s.Body != nil {
		payload = *s.Body
	}
	code := s.Status
	if code == 0 {
		code = http.StatusOK
	}
	if s.Fixture == nil && s.Status != 0 && w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	if s.CutAfterBytes != nil {
		w.WriteHeader(code)
		n := *s.CutAfterBytes
		if n > len(payload) {
			n = len(payload)
		}
		_, _ = io.WriteString(w, payload[:n])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// Abort without a final chunk so the client sees a truncated stream.
		panic(http.ErrAbortHandler)
	}
	w.WriteHeader(code)
	if s.ChunkDelayMS != nil && s.Fixture != nil {
		d := time.Duration(*s.ChunkDelayMS) * time.Millisecond
		for _, part := range strings.SplitAfter(payload, "\n\n") {
			if part == "" {
				continue
			}
			_, _ = io.WriteString(w, part)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(d)
		}
		return
	}
	_, _ = io.WriteString(w, payload)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}
