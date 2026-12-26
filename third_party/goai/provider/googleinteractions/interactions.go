// Package googleinteractions implements Google's Interactions API
// ("google-interactions") for GoAI.
//
// Stateless use only: every request is a POST to
// <baseUrl>/interactions:createPerUserQuota with store=false and the full
// conversation as typed steps (user_input, thought, function_call,
// function_result, model_output). The response is an SSE stream of step events
// (step.start, step.delta, step.stop) closed by interaction.completed. Wire
// shape follows pi's packages/ai/src/api/google-interactions.ts and its test
// fixtures.
package googleinteractions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/internal/httpc"
	"github.com/zendev-sh/goai/internal/sse"
	"github.com/zendev-sh/goai/provider"
)

var (
	_ provider.LanguageModel = (*chatModel)(nil)
	_ provider.CapableModel  = (*chatModel)(nil)
)

const defaultBaseURL = "https://generativelanguage.googleapis.com/v1beta"

// skipThoughtSignature is the sentinel Google documents for replaying function
// calls the model did not sign.
const skipThoughtSignature = "skip_thought_signature_validator"

// Option configures the google-interactions provider.
type Option func(*options)

type options struct {
	tokenSource provider.TokenSource
	baseURL     string
	headers     map[string]string
	httpClient  *http.Client
}

// WithAPIKey sets a static bearer token.
func WithAPIKey(key string) Option {
	return func(o *options) { o.tokenSource = provider.StaticToken(key) }
}

// WithTokenSource sets a dynamic token source for authentication.
func WithTokenSource(ts provider.TokenSource) Option {
	return func(o *options) { o.tokenSource = ts }
}

// WithBaseURL overrides the default base URL.
func WithBaseURL(url string) Option {
	return func(o *options) { o.baseURL = url }
}

// WithHeaders sets additional HTTP headers sent with every request.
func WithHeaders(h map[string]string) Option {
	return func(o *options) { o.headers = h }
}

// WithHTTPClient sets a custom HTTP client for all requests.
func WithHTTPClient(c *http.Client) Option {
	return func(o *options) { o.httpClient = c }
}

// Chat creates a google-interactions language model for the given model ID.
func Chat(modelID string, opts ...Option) provider.LanguageModel {
	o := options{baseURL: defaultBaseURL}
	for _, opt := range opts {
		opt(&o)
	}
	if o.tokenSource == nil {
		if key := os.Getenv("GOOGLE_API_KEY"); key != "" {
			o.tokenSource = provider.StaticToken(key)
		}
	}
	if o.baseURL == defaultBaseURL {
		if base := os.Getenv("GOOGLE_INTERACTIONS_BASE_URL"); base != "" {
			o.baseURL = base
		}
	}
	return &chatModel{id: modelID, opts: o}
}

type chatModel struct {
	id   string
	opts options
}

func (m *chatModel) ModelID() string { return m.id }

func (m *chatModel) Capabilities() provider.ModelCapabilities {
	return provider.ModelCapabilities{
		ToolCall:         true,
		Reasoning:        true,
		InputModalities:  provider.ModalitySet{Text: true, Image: true},
		OutputModalities: provider.ModalitySet{Text: true},
	}
}

func (m *chatModel) token(ctx context.Context) (string, error) {
	if m.opts.tokenSource == nil {
		return "", errors.New("goai: google-interactions: no API key or token source configured")
	}
	return m.opts.tokenSource.Token(ctx)
}

func (m *chatModel) post(ctx context.Context, params provider.GenerateParams) (*http.Response, error) {
	token, err := m.token(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving auth token: %w", err)
	}
	base := strings.TrimRight(m.opts.baseURL, "/")
	body := buildRequest(params, m.id)
	body["_headers"] = map[string]string{"Accept": "text/event-stream"}
	return httpc.DoJSONRequest(ctx, httpc.RequestConfig{
		URL:        base + "/interactions:createPerUserQuota",
		Token:      token,
		Body:       body,
		Headers:    m.opts.headers,
		HTTPClient: m.opts.httpClient,
		ProviderID: "google-interactions",
	}, goai.ParseHTTPErrorWithHeaders)
}

func (m *chatModel) DoGenerate(ctx context.Context, params provider.GenerateParams) (*provider.GenerateResult, error) {
	sr, err := m.DoStream(ctx, params)
	if err != nil {
		return nil, err
	}
	var text, reasoning strings.Builder
	var toolCalls []provider.ToolCall
	var finish provider.FinishReason
	var usage provider.Usage
	var resp provider.ResponseMetadata
	for ch := range sr.Stream {
		switch ch.Type {
		case provider.ChunkText:
			text.WriteString(ch.Text)
		case provider.ChunkReasoning:
			reasoning.WriteString(ch.Text)
		case provider.ChunkToolCall:
			toolCalls = append(toolCalls, provider.ToolCall{ID: ch.ToolCallID, Name: ch.ToolName, Input: json.RawMessage(ch.ToolInput)})
		case provider.ChunkFinish:
			finish, usage, resp = ch.FinishReason, ch.Usage, ch.Response
		case provider.ChunkError:
			return nil, ch.Error
		}
	}
	return &provider.GenerateResult{
		Text: text.String(), Reasoning: reasoning.String(), ToolCalls: toolCalls,
		FinishReason: finish, Usage: usage, Response: resp,
	}, nil
}

func (m *chatModel) DoStream(ctx context.Context, params provider.GenerateParams) (*provider.StreamResult, error) {
	resp, err := m.post(ctx, params)
	if err != nil {
		return nil, err
	}
	body := resp.Body
	return provider.RunStream(ctx, body, func(ctx context.Context, r io.Reader, out chan<- provider.StreamChunk) {
		parseStream(ctx, r, out)
	}), nil
}

// --- Request mapping ---

func buildRequest(p provider.GenerateParams, modelID string) map[string]any {
	body := map[string]any{
		"model":  modelID,
		"store":  false,
		"stream": true,
		"input":  convertMessages(p),
	}
	if p.System != "" {
		body["system_instruction"] = p.System
	}
	if len(p.Tools) > 0 {
		tools := make([]any, 0, len(p.Tools))
		for _, t := range p.Tools {
			params := any(map[string]any{"type": "object"})
			if len(t.InputSchema) > 0 {
				var decoded any
				if json.Unmarshal(t.InputSchema, &decoded) == nil && decoded != nil {
					params = decoded
				}
			}
			tools = append(tools, map[string]any{
				"type": "function", "name": t.Name, "description": t.Description, "parameters": params,
			})
		}
		body["tools"] = tools
	}
	gen := map[string]any{}
	if p.MaxOutputTokens > 0 {
		gen["max_output_tokens"] = p.MaxOutputTokens
	}
	if len(p.Tools) > 0 && p.ToolChoice != "" {
		gen["tool_choice"] = mapToolChoice(p.ToolChoice)
	}
	if len(gen) > 0 {
		body["generation_config"] = gen
	}
	return body
}

func mapToolChoice(tc string) string {
	switch tc {
	case "none":
		return "none"
	case "required", "any":
		return "any"
	default:
		return "auto"
	}
}

func convertMessages(p provider.GenerateParams) []any {
	steps := make([]any, 0, len(p.Messages))
	for _, m := range p.Messages {
		switch m.Role {
		case provider.RoleUser:
			content := contentSteps(m.Content)
			if len(content) > 0 {
				steps = append(steps, map[string]any{"type": "user_input", "content": content})
			}
		case provider.RoleAssistant:
			signed := false
			for _, part := range m.Content {
				switch part.Type {
				case provider.PartReasoning:
					if part.Text == "" {
						continue
					}
					steps = append(steps, map[string]any{
						"type":    "thought",
						"summary": []any{map[string]any{"type": "text", "text": part.Text}},
					})
				case provider.PartText:
					if part.Text == "" {
						continue
					}
					text := map[string]any{"type": "text", "text": part.Text}
					if n := len(steps); n > 0 {
						if prev, ok := steps[n-1].(map[string]any); ok && prev["type"] == "model_output" {
							prev["content"] = append(prev["content"].([]any), text)
							continue
						}
					}
					steps = append(steps, map[string]any{"type": "model_output", "content": []any{text}})
				case provider.PartToolCall:
					if !signed {
						steps = append(steps, map[string]any{"type": "thought", "signature": skipThoughtSignature})
						signed = true
					}
					args := any(map[string]any{})
					if len(part.ToolInput) > 0 {
						var decoded any
						if json.Unmarshal(part.ToolInput, &decoded) == nil && decoded != nil {
							args = decoded
						}
					}
					steps = append(steps, map[string]any{
						"type": "function_call", "id": part.ToolCallID, "name": part.ToolName, "arguments": args,
					})
				}
			}
		case provider.RoleTool:
			for _, part := range m.Content {
				if part.Type != provider.PartToolResult {
					continue
				}
				steps = append(steps, map[string]any{
					"type": "function_result", "call_id": part.ToolCallID, "name": part.ToolName, "result": part.ToolOutput,
				})
			}
		}
	}
	return steps
}

func contentSteps(parts []provider.Part) []any {
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		switch p.Type {
		case provider.PartText:
			if p.Text != "" {
				out = append(out, map[string]any{"type": "text", "text": p.Text})
			}
		case provider.PartImage:
			if mt, data, ok := httpc.ParseDataURL(p.URL); ok {
				out = append(out, map[string]any{"type": "image", "mime_type": mt, "data": data})
			}
		}
	}
	return out
}

// --- Stream parsing ---

type wireEvent struct {
	EventType string `json:"event_type"`
	Index     int    `json:"index"`
	Step      struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"step"`
	Delta struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		Arguments string `json:"arguments"`
		Content   struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"delta"`
	Interaction struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Usage  *struct {
			TotalTokens        int `json:"total_tokens"`
			TotalInputTokens   int `json:"total_input_tokens"`
			TotalCachedTokens  int `json:"total_cached_tokens"`
			TotalOutputTokens  int `json:"total_output_tokens"`
			TotalThoughtTokens int `json:"total_thought_tokens"`
		} `json:"usage"`
	} `json:"interaction"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type openStep struct {
	kind    string // "text" | "thought" | "tool"
	id      string
	name    string
	args    strings.Builder
	started bool
}

func parseStream(ctx context.Context, r io.Reader, out chan<- provider.StreamChunk) {
	defer close(out)
	sc := sse.NewScanner(r)
	blocks := map[int]*openStep{}
	completed := false
	for data, ok := sc.Next(); ok; data, ok = sc.Next() {
		text := strings.TrimSpace(data)
		if text == "" || text == "[DONE]" {
			continue
		}
		var ev wireEvent
		if err := json.Unmarshal([]byte(text), &ev); err != nil {
			continue
		}
		switch ev.EventType {
		case "step.start":
			switch ev.Step.Type {
			case "model_output":
				blocks[ev.Index] = &openStep{kind: "text", started: true}
			case "thought":
				blocks[ev.Index] = &openStep{kind: "thought", started: true}
			case "function_call":
				// step.start carries an empty arguments object; the complete
				// JSON arrives as arguments_delta frames (see pi's StepConverter).
				b := &openStep{kind: "tool", id: ev.Step.ID, name: ev.Step.Name, started: true}
				blocks[ev.Index] = b
				if !provider.TrySend(ctx, out, provider.StreamChunk{
					Type: provider.ChunkToolCallStreamStart, ToolCallID: b.id, ToolName: b.name,
				}) {
					return
				}
			}
		case "step.delta":
			b := blocks[ev.Index]
			if b == nil {
				continue
			}
			switch {
			case ev.Delta.Type == "text" && b.kind == "text":
				if ev.Delta.Text != "" && !provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkText, Text: ev.Delta.Text}) {
					return
				}
			case ev.Delta.Type == "thought_summary" && b.kind == "thought":
				if ev.Delta.Content.Type == "text" && ev.Delta.Content.Text != "" &&
					!provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkReasoning, Text: ev.Delta.Content.Text}) {
					return
				}
			case ev.Delta.Type == "arguments_delta" && b.kind == "tool":
				if ev.Delta.Arguments == "" {
					continue
				}
				b.args.WriteString(ev.Delta.Arguments)
				if !provider.TrySend(ctx, out, provider.StreamChunk{
					Type: provider.ChunkToolCallDelta, ToolCallID: b.id, ToolName: b.name, ToolInput: ev.Delta.Arguments,
				}) {
					return
				}
			}
		case "step.stop":
			b := blocks[ev.Index]
			if b == nil {
				continue
			}
			delete(blocks, ev.Index)
			if b.kind == "tool" {
				args := strings.TrimSpace(b.args.String())
				if args == "" || args == "null" {
					args = "{}"
				}
				if !provider.TrySend(ctx, out, provider.StreamChunk{
					Type: provider.ChunkToolCall, ToolCallID: b.id, ToolName: b.name, ToolInput: args,
				}) {
					return
				}
			}
		case "interaction.completed":
			status := ev.Interaction.Status
			fr := mapStatus(status)
			usage := provider.Usage{}
			if u := ev.Interaction.Usage; u != nil {
				usage = provider.Usage{
					InputTokens:     u.TotalInputTokens - u.TotalCachedTokens,
					OutputTokens:    u.TotalOutputTokens + u.TotalThoughtTokens,
					CacheReadTokens: u.TotalCachedTokens,
					ReasoningTokens: u.TotalThoughtTokens,
					TotalTokens:     u.TotalTokens,
				}
				if usage.TotalTokens == 0 {
					usage.TotalTokens = usage.InputTokens + usage.CacheReadTokens + usage.OutputTokens
				}
			}
			resp := provider.ResponseMetadata{ID: ev.Interaction.ID}
			completed = true
			if !provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkStepFinish, FinishReason: fr}) {
				return
			}
			provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkFinish, FinishReason: fr, Usage: usage, Response: resp})
			return
		case "error":
			msg := "google-interactions stream error"
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			}
			completed = true
			provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkError, Error: errors.New(msg)})
			return
		}
	}
	if err := sc.Err(); err != nil && !completed {
		provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkError, Error: fmt.Errorf("reading stream: %w", err)})
		return
	}
	if !completed {
		provider.TrySend(ctx, out, provider.StreamChunk{
			Type: provider.ChunkError, Error: errors.New("google-interactions stream ended before interaction.completed"),
		})
	}
}

func mapStatus(status string) provider.FinishReason {
	switch status {
	case "completed":
		return provider.FinishStop
	case "requires_action":
		return provider.FinishToolCalls
	case "incomplete":
		return provider.FinishLength
	default:
		return provider.FinishError
	}
}
