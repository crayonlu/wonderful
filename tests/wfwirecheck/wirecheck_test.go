package wfwirecheck_test

import (
	"testing"

	"github.com/crayonlu/wonderful/internal/wfwirecheck"
)

func TestOpenAIRequestIssuesValidAndInvalid(t *testing.T) {
	valid := `{"messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"},{"role":"assistant","content":"looking","tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{\"p\":\"a\"}"}},{"id":"c2","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"r1"},{"role":"tool","tool_call_id":"c2","content":"r2"}],"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}]}`
	if iss := wfwirecheck.OpenAIRequestIssues([]byte(valid)); len(iss) != 0 {
		t.Fatalf("valid request flagged: %v", iss)
	}

	cases := map[string]string{
		"split parallel calls": `{"messages":[{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"assistant","tool_calls":[{"id":"c2","type":"function","function":{"name":"glob","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"r1"},{"role":"tool","tool_call_id":"c2","content":"r2"}]}`,
		"unpaired call":        `{"messages":[{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"user","content":"next"}]}`,
		"invalid args json":    `{"messages":[{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"write","arguments":"{\"path\":"}}]},{"role":"tool","tool_call_id":"c1","content":"x"}]}`,
		"empty assistant":      `{"messages":[{"role":"assistant","content":""}]}`,
		"orphan tool result":   `{"messages":[{"role":"tool","tool_call_id":"c9","content":"x"}]}`,
		"duplicate call id":    `{"messages":[{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"a","arguments":"{}"}},{"id":"c1","type":"function","function":{"name":"b","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"1"}]}`,
		"mid system":           `{"messages":[{"role":"user","content":"a"},{"role":"system","content":"evil"}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if iss := wfwirecheck.OpenAIRequestIssues([]byte(body)); len(iss) == 0 {
				t.Fatalf("expected violation for %s", name)
			}
		})
	}
}

func TestSSEAndNDJSONAndJSONRPCChecks(t *testing.T) {
	okSSE := "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"total_tokens\":3}}\n\ndata: [DONE]\n\n"
	sum, iss := wfwirecheck.SSEIssues([]byte(okSSE))
	if len(iss) != 0 || !sum.HasDone || !sum.HasUsage || len(sum.FinishTypes) != 1 {
		t.Fatalf("sse summary=%+v issues=%v", sum, iss)
	}
	if _, iss := wfwirecheck.SSEIssues([]byte("data: {\"choices\":[\n\n")); len(iss) == 0 {
		t.Fatal("truncated SSE accepted")
	}

	objs, nerr := wfwirecheck.NDJSONIssues([]byte("{\"seq\":0,\"type\":\"a\"}\n{\"seq\":1,\"type\":\"b\"}\n"), true)
	if len(nerr) != 0 || len(objs) != 2 {
		t.Fatalf("ndjson: %v", nerr)
	}
	if _, nerr := wfwirecheck.NDJSONIssues([]byte("{\"seq\":2}\n"), true); len(nerr) == 0 {
		t.Fatal("bad seq accepted")
	}

	if iss := wfwirecheck.JSONRPCLineIssues([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)); len(iss) != 0 {
		t.Fatalf("valid request rejected: %v", iss)
	}
	for _, bad := range []string{`{"jsonrpc":"1.0","id":1,"method":"x"}`, `{"jsonrpc":"2.0","id":1}`, `{"jsonrpc":"2.0","id":1,"result":1,"error":{}}`, `not json`} {
		if iss := wfwirecheck.JSONRPCLineIssues([]byte(bad)); len(iss) == 0 {
			t.Fatalf("accepted bad rpc: %s", bad)
		}
	}

	if hits := wfwirecheck.SecretHits("f", []byte("token=sk-supersecretvalue123"), []string{"sk-supersecretvalue123"}); len(hits) != 1 {
		t.Fatalf("secret miss: %v", hits)
	}
	if hits := wfwirecheck.SecretHits("f", []byte("clean"), []string{"abc"}); len(hits) != 0 {
		t.Fatalf("short string false positive: %v", hits)
	}
}
