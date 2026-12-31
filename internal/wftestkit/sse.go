package wftestkit

import (
	"fmt"
	"strings"
)

// Usage is the token accounting a scripted response reports. Cache and
// reasoning fields are omitted from the wire when zero, so existing fixtures
// keep their bytes.
type Usage struct {
	Input, Output, Total  int
	CacheRead, CacheWrite int
	Reasoning             int
}

// openAIUsage renders an OpenAI usage object.
func openAIUsage(u *Usage) string {
	s := fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d`,
		u.Input, u.Output, u.Total)
	if u.CacheRead > 0 {
		s += fmt.Sprintf(`,"prompt_tokens_details":{"cached_tokens":%d}`, u.CacheRead)
	}
	if u.Reasoning > 0 {
		s += fmt.Sprintf(`,"completion_tokens_details":{"reasoning_tokens":%d}`, u.Reasoning)
	}
	return s + "}"
}

// SSEOpenAIReasoningThenText renders a reasoning_content delta followed by a
// visible text delta, matching OpenAI-compatible gateways that stream thinking
// before the reply (issue 0863).
func SSEOpenAIReasoningThenText(reasoning, text, finish string, u *Usage) string {
	var b strings.Builder
	openAIChunk(&b, `"delta":{"reasoning_content":`+quote(reasoning)+`}`, "null", "")
	openAIChunk(&b, `"delta":{"content":`+quote(text)+`}`, "null", "")
	if finish != "" || u != nil {
		usage := "null"
		if u != nil {
			usage = openAIUsage(u)
		}
		openAIChunk(&b, `"delta":{}`, quote(finish), usage)
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// SSEOpenAIText renders an OpenAI chat-completions SSE stream with one text
// delta and an optional finish/usage chunk.
func SSEOpenAIText(text, finish string, u *Usage) string {
	var b strings.Builder
	openAIChunk(&b, `"delta":{"content":`+quote(text)+`}`, "null", "")
	if finish != "" || u != nil {
		usage := "null"
		if u != nil {
			usage = openAIUsage(u)
		}
		openAIChunk(&b, `"delta":{}`, quote(finish), usage)
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// SSEOpenAITextChunks renders one text delta per chunk, so a consumer that
// concatenates deltas is exercised.
func SSEOpenAITextChunks(chunks []string, finish string, u *Usage) string {
	var b strings.Builder
	for _, c := range chunks {
		openAIChunk(&b, `"delta":{"content":`+quote(c)+`}`, "null", "")
	}
	usage := "null"
	if u != nil {
		usage = openAIUsage(u)
	}
	openAIChunk(&b, `"delta":{}`, quote(finish), usage)
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// SSEOpenAIToolCall renders a tool call whose JSON arguments arrive in two
// deltas, which is what a real provider does.
func SSEOpenAIToolCall(id, name, args string) string {
	head, tail := splitArgs(args)
	var b strings.Builder
	b.WriteString("data: " + `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":` + quote(id) +
		`,"type":"function","function":{"name":` + quote(name) + `,"arguments":` + quote(head) + `}}]},"finish_reason":null}]}` + "\n\n")
	b.WriteString("data: " + `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":` + quote(tail) +
		`}}]},"finish_reason":null}]}` + "\n\n")
	openAIChunk(&b, `"delta":{}`, `"tool_calls"`, "")
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// SSEAnthropicText renders an Anthropic Messages SSE stream with one text block.
func SSEAnthropicText(text string, u *Usage) string {
	var b strings.Builder
	b.WriteString("data: " + fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_1","model":"m","usage":%s}}`, anthropicStartUsage(u)) + "\n\n")
	b.WriteString("data: " + `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n")
	b.WriteString("data: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + quote(text) + `}}` + "\n\n")
	b.WriteString("data: " + `{"type":"content_block_stop","index":0}` + "\n\n")
	out := 0
	if u != nil {
		out = u.Output
	}
	b.WriteString("data: " + fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":%d}}`, out) + "\n\n")
	b.WriteString("data: " + `{"type":"message_stop"}` + "\n\n")
	return b.String()
}

// anthropicStartUsage renders the message_start usage. Anthropic reports input
// tokens without the cache counters, so they are separate fields.
func anthropicStartUsage(u *Usage) string {
	in, cr, cw := 0, 0, 0
	if u != nil {
		in, cr, cw = u.Input, u.CacheRead, u.CacheWrite
	}
	s := fmt.Sprintf(`{"input_tokens":%d`, in)
	if cr > 0 {
		s += fmt.Sprintf(`,"cache_read_input_tokens":%d`, cr)
	}
	if cw > 0 {
		s += fmt.Sprintf(`,"cache_creation_input_tokens":%d`, cw)
	}
	return s + "}"
}

// SSEAnthropicToolUse renders an Anthropic tool_use block with split JSON input.
func SSEAnthropicToolUse(id, name, args string) string {
	head, tail := splitArgs(args)
	var b strings.Builder
	b.WriteString("data: " + `{"type":"message_start","message":{"id":"msg_1","model":"m","usage":{"input_tokens":3}}}` + "\n\n")
	b.WriteString("data: " + `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":` + quote(id) + `,"name":` + quote(name) + `,"input":{}}}` + "\n\n")
	b.WriteString("data: " + `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + quote(head) + `}}` + "\n\n")
	b.WriteString("data: " + `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + quote(tail) + `}}` + "\n\n")
	b.WriteString("data: " + `{"type":"content_block_stop","index":0}` + "\n\n")
	b.WriteString("data: " + `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":4}}` + "\n\n")
	b.WriteString("data: " + `{"type":"message_stop"}` + "\n\n")
	return b.String()
}

func openAIChunk(b *strings.Builder, delta, finish, usage string) {
	fmt.Fprintf(b, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,%s,\"finish_reason\":%s}]", delta, finish)
	if usage != "" {
		fmt.Fprintf(b, ",\"usage\":%s", usage)
	}
	b.WriteString("}\n\n")
}

func quote(s string) string { return fmt.Sprintf("%q", s) }

func splitArgs(args string) (string, string) {
	if len(args) < 2 {
		return args, ""
	}
	n := len(args) / 2
	return args[:n], args[n:]
}
