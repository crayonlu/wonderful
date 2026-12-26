// Package pi implements pi's own message protocol ("pi-messages") for GoAI.
//
// A request is a single POST of {model, context, options} to <baseUrl>/messages;
// the response is an SSE stream of serialized assistant-message events
// terminated by a `done` or `error` event. Wire shape follows pi's
// packages/ai/src/api/pi-messages.ts and its test fixtures.
package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/internal/httpc"
	"github.com/zendev-sh/goai/internal/sse"
	"github.com/zendev-sh/goai/provider"
)

var (
	_ provider.LanguageModel = (*chatModel)(nil)
	_ provider.CapableModel  = (*chatModel)(nil)
)

// Option configures the pi-messages provider.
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

// Chat creates a pi-messages language model for the given model ID.
func Chat(modelID string, opts ...Option) provider.LanguageModel {
	o := options{baseURL: os.Getenv("PI_BASE_URL")}
	for _, opt := range opts {
		opt(&o)
	}
	if o.tokenSource == nil {
		if key := os.Getenv("PI_API_KEY"); key != "" {
			o.tokenSource = provider.StaticToken(key)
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
		Temperature:      true,
		ToolCall:         true,
		InputModalities:  provider.ModalitySet{Text: true, Image: true},
		OutputModalities: provider.ModalitySet{Text: true},
	}
}

const (
	maxResponseBytes = 64 << 20
	maxErrorBytes    = 1 << 20
)

func (m *chatModel) token(ctx context.Context) (string, error) {
	if m.opts.tokenSource == nil {
		return "", errors.New("goai: pi: no API key or token source configured")
	}
	return m.opts.tokenSource.Token(ctx)
}

func (m *chatModel) post(ctx context.Context, params provider.GenerateParams) (*http.Response, error) {
	token, err := m.token(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving auth token: %w", err)
	}
	base := strings.TrimRight(m.opts.baseURL, "/")
	if base == "" {
		return nil, errors.New("goai: pi: base URL is required")
	}
	body := buildRequest(params, m.id)
	body["_headers"] = map[string]string{"Accept": "text/event-stream"}
	return httpc.DoJSONRequest(ctx, httpc.RequestConfig{
		URL:        base + "/messages",
		Token:      token,
		Body:       body,
		Headers:    m.opts.headers,
		HTTPClient: m.opts.httpClient,
		ProviderID: "pi",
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

func emptyPiUsage() map[string]any {
	return map[string]any{
		"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 0,
		"cost": map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0},
	}
}

func buildRequest(p provider.GenerateParams, modelID string) map[string]any {
	now := time.Now().UnixMilli()
	msgs := make([]any, 0, len(p.Messages)+1)
	// goai's PartToolResult carries only the call id; pi's toolResult message
	// requires the tool name, so recover it from the earlier assistant call.
	toolNames := map[string]string{}
	if p.System != "" || len(p.Tools) > 0 {
		sys := map[string]any{"role": "system", "content": p.System, "timestamp": 0}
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
				tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "parameters": params})
			}
			sys["toolsAdded"] = tools
		}
		msgs = append(msgs, sys)
	}
	for _, m := range p.Messages {
		switch m.Role {
		case provider.RoleUser:
			msgs = append(msgs, map[string]any{"role": "user", "content": userContent(m.Content), "timestamp": now})
		case provider.RoleAssistant:
			blocks := make([]any, 0, len(m.Content))
			for _, part := range m.Content {
				switch part.Type {
				case provider.PartText:
					if part.Text != "" {
						blocks = append(blocks, map[string]any{"type": "text", "text": part.Text})
					}
				case provider.PartReasoning:
					if part.Text != "" {
						blocks = append(blocks, map[string]any{"type": "thinking", "thinking": part.Text})
					}
				case provider.PartToolCall:
					args := map[string]any{}
					if len(part.ToolInput) > 0 {
						var decoded map[string]any
						if json.Unmarshal(part.ToolInput, &decoded) == nil && decoded != nil {
							args = decoded
						}
					}
					toolNames[part.ToolCallID] = part.ToolName
					blocks = append(blocks, map[string]any{
						"type": "toolCall", "id": part.ToolCallID, "name": part.ToolName, "arguments": args,
					})
				}
			}
			msgs = append(msgs, map[string]any{
				"role": "assistant", "content": blocks, "api": "pi-messages", "provider": "pi",
				"model": modelID, "usage": emptyPiUsage(), "stopReason": "stop", "timestamp": now,
			})
		case provider.RoleTool:
			for _, part := range m.Content {
				if part.Type != provider.PartToolResult {
					continue
				}
				msgs = append(msgs, map[string]any{
					"role": "toolResult", "toolCallId": part.ToolCallID, "toolName": toolNames[part.ToolCallID],
					"content": []any{map[string]any{"type": "text", "text": part.ToolOutput}},
					"isError": false, "timestamp": now,
				})
			}
		}
	}
	opts := map[string]any{}
	if p.MaxOutputTokens > 0 {
		opts["maxTokens"] = p.MaxOutputTokens
	}
	if p.Temperature != nil {
		opts["temperature"] = *p.Temperature
	}
	if tc := piToolChoice(p.ToolChoice); tc != nil {
		opts["toolChoice"] = tc
	}
	body := map[string]any{"model": modelID, "context": map[string]any{"messages": msgs}}
	if len(opts) > 0 {
		body["options"] = opts
	}
	return body
}

func userContent(parts []provider.Part) any {
	var texts []string
	var images []any
	for _, p := range parts {
		switch p.Type {
		case provider.PartText:
			texts = append(texts, p.Text)
		case provider.PartImage:
			if mt, data, ok := httpc.ParseDataURL(p.URL); ok {
				images = append(images, map[string]any{"type": "image", "data": data, "mimeType": mt})
			}
		}
	}
	if len(images) == 0 {
		return strings.Join(texts, "\n")
	}
	blocks := make([]any, 0, len(texts)+len(images))
	for _, t := range texts {
		if t != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": t})
		}
	}
	blocks = append(blocks, images...)
	return blocks
}

func piToolChoice(tc string) any {
	switch tc {
	case "":
		return nil
	case "auto", "none", "required":
		return tc
	default:
		return map[string]any{"type": "function", "function": map[string]any{"name": tc}}
	}
}

// --- Stream parsing ---

type wireEvent struct {
	Type         string          `json:"type"`
	ContentIndex int             `json:"contentIndex"`
	Delta        string          `json:"delta"`
	ID           string          `json:"id"`
	ToolName     string          `json:"toolName"`
	ToolCall     json.RawMessage `json:"toolCall"`
	Reason       string          `json:"reason"`
	Usage        struct {
		Input       int `json:"input"`
		Output      int `json:"output"`
		CacheRead   int `json:"cacheRead"`
		CacheWrite  int `json:"cacheWrite"`
		TotalTokens int `json:"totalTokens"`
		Reasoning   int `json:"reasoning"`
	} `json:"usage"`
	ResponseID    string `json:"responseId"`
	ResponseModel string `json:"responseModel"`
	ErrorMessage  string `json:"errorMessage"`
}

type toolCallBody struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func parseStream(ctx context.Context, r io.Reader, out chan<- provider.StreamChunk) {
	defer close(out)
	sc := sse.NewScanner(r)
	type pending struct {
		id, name string
		args     strings.Builder
	}
	tools := map[int]*pending{}
	finished := false
	for data, ok := sc.Next(); ok; data, ok = sc.Next() {
		text := strings.TrimSpace(data)
		if text == "" || text == "[DONE]" {
			continue
		}
		var ev wireEvent
		if err := json.Unmarshal([]byte(text), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "text_delta":
			if ev.Delta != "" && !provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkText, Text: ev.Delta}) {
				return
			}
		case "thinking_delta":
			if ev.Delta != "" && !provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkReasoning, Text: ev.Delta}) {
				return
			}
		case "toolcall_start":
			p := &pending{id: ev.ID, name: ev.ToolName}
			tools[ev.ContentIndex] = p
			if !provider.TrySend(ctx, out, provider.StreamChunk{
				Type: provider.ChunkToolCallStreamStart, ToolCallID: p.id, ToolName: p.name,
			}) {
				return
			}
		case "toolcall_delta":
			p := tools[ev.ContentIndex]
			if p == nil || ev.Delta == "" {
				continue
			}
			p.args.WriteString(ev.Delta)
			if !provider.TrySend(ctx, out, provider.StreamChunk{
				Type: provider.ChunkToolCallDelta, ToolCallID: p.id, ToolName: p.name, ToolInput: ev.Delta,
			}) {
				return
			}
		case "toolcall_end":
			p := tools[ev.ContentIndex]
			if p == nil {
				continue
			}
			delete(tools, ev.ContentIndex)
			id, name, input := p.id, p.name, p.args.String()
			if len(ev.ToolCall) > 0 {
				var tc toolCallBody
				if json.Unmarshal(ev.ToolCall, &tc) == nil {
					if tc.ID != "" {
						id = tc.ID
					}
					if tc.Name != "" {
						name = tc.Name
					}
					if len(tc.Arguments) > 0 {
						input = string(tc.Arguments)
					}
				}
			}
			if strings.TrimSpace(input) == "" || strings.TrimSpace(input) == "null" {
				input = "{}"
			}
			if !provider.TrySend(ctx, out, provider.StreamChunk{
				Type: provider.ChunkToolCall, ToolCallID: id, ToolName: name, ToolInput: input,
			}) {
				return
			}
		case "done":
			fr := mapFinish(ev.Reason)
			usage := mapUsage(ev)
			resp := provider.ResponseMetadata{ID: ev.ResponseID, Model: ev.ResponseModel}
			if !provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkStepFinish, FinishReason: fr}) {
				return
			}
			finished = true
			provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkFinish, FinishReason: fr, Usage: usage, Response: resp})
			return
		case "error":
			msg := ev.ErrorMessage
			if msg == "" {
				msg = "pi-messages stream error"
			}
			finished = true
			provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkError, Error: errors.New(msg)})
			return
		}
	}
	if err := sc.Err(); err != nil && !finished {
		provider.TrySend(ctx, out, provider.StreamChunk{Type: provider.ChunkError, Error: fmt.Errorf("reading stream: %w", err)})
		return
	}
	if !finished {
		provider.TrySend(ctx, out, provider.StreamChunk{
			Type: provider.ChunkError, Error: errors.New("pi-messages stream ended without a terminal event"),
		})
	}
}

func mapFinish(reason string) provider.FinishReason {
	switch reason {
	case "stop":
		return provider.FinishStop
	case "length":
		return provider.FinishLength
	case "toolUse":
		return provider.FinishToolCalls
	default:
		return provider.FinishOther
	}
}

func mapUsage(ev wireEvent) provider.Usage {
	u := provider.Usage{
		InputTokens:      ev.Usage.Input,
		OutputTokens:     ev.Usage.Output,
		CacheReadTokens:  ev.Usage.CacheRead,
		CacheWriteTokens: ev.Usage.CacheWrite,
		ReasoningTokens:  ev.Usage.Reasoning,
		TotalTokens:      ev.Usage.TotalTokens,
	}
	if u.TotalTokens == 0 {
		u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	}
	return u
}
