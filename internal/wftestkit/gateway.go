package wftestkit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// GatewayPolicy is the request contract the strict gateway enforces. A
// violation is answered with 400 and a typed error code, which turns a context
// bug (over-budget history, changed prefix, orphan tool call) into a hard
// failure instead of a silently accepted request.
type GatewayPolicy struct {
	// MaxPromptTokens rejects requests whose estimated prompt size
	// (len(body)/4) exceeds the budget.
	MaxPromptTokens int
	// RequireSystemPrefix rejects requests whose body does not contain it.
	RequireSystemPrefix string
	// RequireToolPairing rejects an assistant tool call without a result.
	RequireToolPairing bool
	// MaxMessages rejects requests with more messages than this.
	MaxMessages int
}

// GatewayError is the JSON body returned on rejection.
type GatewayError struct {
	Error struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error"`
}

// StrictGateway proxies to a FakeProvider and rejects contract violations.
type StrictGateway struct {
	srv      *httptest.Server
	upstream *FakeProvider
	policy   GatewayPolicy
	rejected atomic.Int32
}

// StartGateway starts the gateway in front of upstream.
func StartGateway(t testing.TB, upstream *FakeProvider, policy GatewayPolicy) *StrictGateway {
	t.Helper()
	g := &StrictGateway{upstream: upstream, policy: policy}
	g.srv = httptest.NewServer(http.HandlerFunc(g.handle))
	t.Cleanup(g.srv.Close)
	return g
}

// BaseURL is the loopback origin to configure as a provider base URL.
func (g *StrictGateway) BaseURL() string { return g.srv.URL }

// Rejected is the number of requests the gateway refused.
func (g *StrictGateway) Rejected() int { return int(g.rejected.Load()) }

func (g *StrictGateway) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		g.reject(w, http.StatusBadRequest, "body_unreadable", err.Error())
		return
	}
	if reason, msg := g.validate(body); reason != "" {
		g.reject(w, http.StatusBadRequest, reason, msg)
		return
	}
	target := g.upstream.BaseURL() + r.URL.Path
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, strings.NewReader(string(body)))
	if err != nil {
		g.reject(w, http.StatusBadGateway, "proxy_request", err.Error())
		return
	}
	req.Header = r.Header.Clone()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.reject(w, http.StatusBadGateway, "proxy_upstream", err.Error())
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func (g *StrictGateway) reject(w http.ResponseWriter, status int, reason, msg string) {
	g.rejected.Add(1)
	var e GatewayError
	e.Error.Code = reason
	e.Error.Message = msg
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}

func (g *StrictGateway) validate(body []byte) (reason, msg string) {
	if g.policy.MaxPromptTokens > 0 {
		if est := len(body) / 4; est > g.policy.MaxPromptTokens {
			return "context_overflow", "prompt exceeds budget"
		}
	}
	if g.policy.RequireSystemPrefix != "" && !strings.Contains(string(body), g.policy.RequireSystemPrefix) {
		return "prefix_changed", "system prefix missing"
	}
	var req struct {
		System   json.RawMessage `json:"system"`
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return "invalid_json", err.Error()
	}
	if g.policy.MaxMessages > 0 && len(req.Messages) > g.policy.MaxMessages {
		return "too_many_messages", "message count exceeds budget"
	}
	if g.policy.RequireToolPairing {
		calls := map[string]bool{}
		results := map[string]bool{}
		for _, m := range req.Messages {
			for _, c := range m.ToolCalls {
				calls[c.ID] = true
			}
			if m.ToolCallID != "" {
				results[m.ToolCallID] = true
			}
			collectAnthropicBlocks(m.Content, calls, results)
		}
		for id := range calls {
			if !results[id] {
				return "orphan_tool_call", "tool call without result: " + id
			}
		}
	}
	return "", ""
}

// collectAnthropicBlocks adds tool_use / tool_result ids from an Anthropic
// content array to the pairing sets.
func collectAnthropicBlocks(raw json.RawMessage, calls, results map[string]bool) {
	if len(raw) == 0 {
		return
	}
	var blocks []struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		ToolUseID string `json:"tool_use_id"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			calls[b.ID] = true
		case "tool_result":
			results[b.ToolUseID] = true
		}
	}
}
