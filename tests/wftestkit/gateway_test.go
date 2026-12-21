package wftestkit_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func post(t *testing.T, url, body string) (int, wftestkit.GatewayError) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var ge wftestkit.GatewayError
	if len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, &ge)
	}
	return resp.StatusCode, ge
}

func validBody() string {
	return `{"model":"m","system":"You are terse.","messages":[{"role":"user","content":"hi"}]}`
}

// AC-0901-7 (gateway half): a context bug becomes a hard 400, not a request the
// model happily accepts.
func TestStrictGatewayRejectsContractViolations(t *testing.T) {
	ok := wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil))
	p := wftestkit.StartFakeProvider(t, ok, ok, ok, ok)
	g := wftestkit.StartGateway(t, p, wftestkit.GatewayPolicy{
		MaxPromptTokens:     200,
		RequireSystemPrefix: "You are terse.",
		RequireToolPairing:  true,
		MaxMessages:         4,
	})
	url := g.BaseURL() + "/chat/completions"

	t.Run("over_budget", func(t *testing.T) {
		body := `{"model":"m","messages":[{"role":"user","content":"` + strings.Repeat("x", 4000) + `"}]}`
		code, ge := post(t, url, body)
		if code != http.StatusBadRequest || ge.Error.Code != "context_overflow" {
			t.Fatalf("code=%d err=%+v", code, ge)
		}
	})

	t.Run("prefix_changed", func(t *testing.T) {
		body := `{"model":"m","system":"a different prompt","messages":[{"role":"user","content":"hi"}]}`
		code, ge := post(t, url, body)
		if code != http.StatusBadRequest || ge.Error.Code != "prefix_changed" {
			t.Fatalf("code=%d err=%+v", code, ge)
		}
	})

	t.Run("orphan_tool_call", func(t *testing.T) {
		body := `{"model":"m","system":"You are terse.","messages":[` +
			`{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{}"}}]},` +
			`{"role":"user","content":"continue"}]}`
		code, ge := post(t, url, body)
		if code != http.StatusBadRequest || ge.Error.Code != "orphan_tool_call" {
			t.Fatalf("code=%d err=%+v", code, ge)
		}
	})

	t.Run("paired_tool_call_passes", func(t *testing.T) {
		body := `{"model":"m","system":"You are terse.","messages":[` +
			`{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{}"}}]},` +
			`{"role":"tool","tool_call_id":"call_1","content":"ok"}]}`
		if code, ge := post(t, url, body); code != http.StatusOK {
			t.Fatalf("valid request rejected: code=%d err=%+v", code, ge)
		}
	})

	if g.Rejected() != 3 {
		t.Fatalf("rejected = %d, want 3", g.Rejected())
	}
}

// The gateway is usable as a provider base URL, so a real request path is
// covered end to end, including the failure the gateway reports.
func TestStrictGatewayBehindProvider(t *testing.T) {
	ok := wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 1, Output: 1, Total: 2}))
	p := wftestkit.StartFakeProvider(t, ok, ok)
	g := wftestkit.StartGateway(t, p, wftestkit.GatewayPolicy{RequireSystemPrefix: "You are terse."})

	resetModels(t)
	register(t, "m", g.BaseURL(), message.WireOpenAIChatCompletions)
	r := collect(provider(), userRequest(t, "m", message.WireOpenAIChatCompletions))
	if r.err != nil {
		t.Fatalf("valid request failed: %v", r.err)
	}
	if r.text != "ok" {
		t.Fatalf("text = %q", r.text)
	}
	if g.Rejected() != 0 {
		t.Fatalf("valid request was rejected")
	}

	// A changed system prompt is refused with 400, which the provider maps to a
	// typed error instead of accepting the request.
	tight := wftestkit.StartGateway(t, p, wftestkit.GatewayPolicy{RequireSystemPrefix: "not in the body"})
	register(t, "m2", tight.BaseURL(), message.WireOpenAIChatCompletions)
	r2 := collect(provider(), userRequest(t, "m2", message.WireOpenAIChatCompletions))
	if r2.err == nil {
		t.Fatal("gateway rejection must surface as an error")
	}
	if wfcore.CodeOf(r2.err) != wfcore.WF2002 {
		t.Fatalf("code = %v, want WF2002", wfcore.CodeOf(r2.err))
	}
}
