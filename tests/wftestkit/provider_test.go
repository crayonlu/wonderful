package wftestkit_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/zendev-sh/goai/provider/anthropic"
	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func resetModels(t *testing.T) {
	t.Helper()
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
}

func register(t *testing.T, id, baseURL string, wire message.WireFormat) {
	t.Helper()
	var lm = openai.Chat(id, openai.WithAPIKey("test"), openai.WithBaseURL(baseURL))
	if wire == message.WireAnthropicMessages {
		lm = anthropic.Chat(id, anthropic.WithAPIKey("test"), anthropic.WithBaseURL(baseURL))
	}
	wfprovider.RegisterModel(id, lm, wire)
}

func userRequest(t *testing.T, model string, wire message.WireFormat) *wfcore.Request {
	t.Helper()
	sys := message.NewSystemPrompt([]byte("You are terse."))
	b := message.NewTurnBuilder(1)
	if err := b.Add(message.ItemUser{ID: "u1", Gen: 1, Content: []message.Content{{Type: "text", Text: "Say exactly: pong"}}}); err != nil {
		t.Fatal(err)
	}
	turn, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	proj, err := message.Project([]message.SessionEvent{{Kind: "turn", Turn: turn}})
	if err != nil {
		t.Fatal(err)
	}
	return &wfcore.Request{Model: model, WireFormat: wire, System: sys.Bytes(), Messages: proj.Messages()}
}

type streamResult struct {
	text   string
	calls  []*message.ItemToolCall
	finish message.StopReason
	usage  *wfcore.Usage
	err    error
}

func collect(p wfcore.Provider, req *wfcore.Request) streamResult {
	var r streamResult
	s, err := p.Stream(context.Background(), req)
	if err != nil {
		r.err = err
		return r
	}
	for {
		d, ok, err := s.Next()
		if err != nil {
			r.err = err
			return r
		}
		if !ok {
			return r
		}
		r.text += d.Text
		if d.ToolCall != nil {
			r.calls = append(r.calls, d.ToolCall)
		}
		if d.FinishReason != "" {
			r.finish = d.FinishReason
		}
		if d.Usage != nil {
			r.usage = d.Usage
		}
	}
}

func provider() wfcore.Provider { return wfprovider.New().(wfcore.Provider) }

// AC-0901-1: one loopback server serves both wire families, and the recorded
// request tells the two apart.
func TestFakeProviderServesBothWireFormats(t *testing.T) {
	openaiSSE := wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})
	anthropicSSE := wftestkit.SSEAnthropicText("pong", &wftestkit.Usage{Input: 7, Output: 2})
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(openaiSSE), wftestkit.TextStep(anthropicSSE))

	resetModels(t)
	register(t, "fake/openai", p.BaseURL(), message.WireOpenAIChatCompletions)
	register(t, "fake/anthropic", p.BaseURL(), message.WireAnthropicMessages)

	o := collect(provider(), userRequest(t, "fake/openai", message.WireOpenAIChatCompletions))
	if o.err != nil {
		t.Fatalf("openai stream: %v", o.err)
	}
	if o.text != "pong" || o.finish != message.StopEndTurn {
		t.Fatalf("openai text=%q finish=%q", o.text, o.finish)
	}
	if o.usage == nil || o.usage.TotalTokens != 6 {
		t.Fatalf("openai usage = %+v", o.usage)
	}

	a := collect(provider(), userRequest(t, "fake/anthropic", message.WireAnthropicMessages))
	if a.err != nil {
		t.Fatalf("anthropic stream: %v", a.err)
	}
	if a.text != "pong" || a.finish != message.StopEndTurn {
		t.Fatalf("anthropic text=%q finish=%q", a.text, a.finish)
	}
	if a.usage == nil || a.usage.InputTokens != 7 || a.usage.OutputTokens != 2 {
		t.Fatalf("anthropic usage = %+v", a.usage)
	}

	reqs := p.Requests()
	if len(reqs) != 2 {
		t.Fatalf("hits = %d, want 2", len(reqs))
	}
	if reqs[0].Wire != wftestkit.WireOpenAI || reqs[1].Wire != wftestkit.WireAnthropic {
		t.Fatalf("wires = %s,%s", reqs[0].Wire, reqs[1].Wire)
	}
	if !strings.Contains(string(reqs[0].Body), `"role":"user"`) {
		t.Fatalf("openai body lost the user message: %s", reqs[0].Body)
	}
}

// Fixtures on disk are the same contract as the builders, so a captured real
// stream can be replayed without code changes.
func TestSSEFixturesFromDisk(t *testing.T) {
	for _, tc := range []struct {
		file, model string
		wire        message.WireFormat
	}{
		{"openai-text-basic.sse", "fx/openai", message.WireOpenAIChatCompletions},
		{"anthropic-text-basic.sse", "fx/anthropic", message.WireAnthropicMessages},
	} {
		t.Run(tc.file, func(t *testing.T) {
			b, err := os.ReadFile("../testdata/sse/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(string(b)))
			resetModels(t)
			register(t, tc.model, p.BaseURL(), tc.wire)
			r := collect(provider(), userRequest(t, tc.model, tc.wire))
			if r.err != nil {
				t.Fatal(r.err)
			}
			if r.text != "Hello world" {
				t.Fatalf("text = %q", r.text)
			}
			if r.usage == nil || r.usage.TotalTokens != 11 {
				t.Fatalf("usage = %+v", r.usage)
			}
		})
	}
}

// A tool call split across deltas must be reassembled, not dropped.
func TestOpenAIToolCallSplitAcrossDeltas(t *testing.T) {
	b, err := os.ReadFile("../testdata/sse/openai-tool-call.sse")
	if err != nil {
		t.Fatal(err)
	}
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(string(b)))
	resetModels(t)
	register(t, "fx/tools", p.BaseURL(), message.WireOpenAIChatCompletions)
	r := collect(provider(), userRequest(t, "fx/tools", message.WireOpenAIChatCompletions))
	if r.err != nil {
		t.Fatal(r.err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(r.calls))
	}
	c := r.calls[0]
	if string(c.ID) != "call_1" || c.Name != "read" {
		t.Fatalf("call = %+v", c)
	}
	if strings.TrimSpace(string(c.Arguments)) != `{"path":"a.txt"}` {
		t.Fatalf("arguments = %s", c.Arguments)
	}
	if r.finish != message.StopToolUse {
		t.Fatalf("finish = %q, want tool_use", r.finish)
	}
}
