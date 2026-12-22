package wfprovider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// CountTokens calls the Anthropic count_tokens endpoint for the exact prompt.
// It is optional: models without a registered endpoint return WF2006, and the
// engine falls back to the calibrated estimate.
func (p *goaiProvider) CountTokens(ctx context.Context, model string, system []byte, msgs []message.Message) (uint64, error) {
	gm, ok := lookupModel(model)
	if !ok {
		return 0, errProvider(wfcore.WF2006, "unknown model "+model)
	}
	if gm.count == nil || gm.wire != message.WireAnthropicMessages {
		return 0, errProvider(wfcore.WF2006, "count_tokens is unsupported for model "+model)
	}
	body, err := anthropicCountBody(model, system, msgs)
	if err != nil {
		return 0, err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, errProvider(wfcore.WF2006, "encode count_tokens request: "+err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, countURL(gm.count.baseURL), bytes.NewReader(payload))
	if err != nil {
		return 0, errProvider(wfcore.WF2006, "build count_tokens request: "+err.Error())
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	if gm.count.apiKey != "" {
		req.Header.Set("x-api-key", gm.count.apiKey)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, errProvider(wfcore.WF2006, "count_tokens: "+err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, errProvider(wfcore.WF2006, "count_tokens read: "+err.Error())
	}
	if resp.StatusCode != http.StatusOK {
		return 0, errProvider(wfcore.WF2006,
			fmt.Sprintf("count_tokens status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	var out struct {
		InputTokens uint64 `json:"input_tokens"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, errProvider(wfcore.WF2006, "count_tokens decode: "+err.Error())
	}
	if out.InputTokens == 0 {
		return 0, errProvider(wfcore.WF2006, "count_tokens returned zero")
	}
	return out.InputTokens, nil
}

func countURL(base string) string {
	if base == "" {
		base = "https://api.anthropic.com"
	}
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1") {
		return base + "/messages/count_tokens"
	}
	return base + "/v1/messages/count_tokens"
}

type anthropicCountRequest struct {
	Model    string                `json:"model"`
	System   string                `json:"system,omitempty"`
	Messages []anthropicCountEntry `json:"messages"`
}

type anthropicCountEntry struct {
	Role    string             `json:"role"`
	Content []anthropicContent `json:"content"`
}

type anthropicContent struct {
	Type      string             `json:"type"`
	Text      string             `json:"text,omitempty"`
	ID        string             `json:"id,omitempty"`
	Name      string             `json:"name,omitempty"`
	Input     json.RawMessage    `json:"input,omitempty"`
	ToolUseID string             `json:"tool_use_id,omitempty"`
	Content   string             `json:"content,omitempty"`
	Source    *anthropicImageSrc `json:"source,omitempty"`
}

type anthropicImageSrc struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

// anthropicCountBody maps canonical messages to the Anthropic counting shape.
// Only the fields that change the token count are sent; tools live in the
// system prompt in wonderful, so they are already covered by System.
func anthropicCountBody(model string, system []byte, msgs []message.Message) (*anthropicCountRequest, error) {
	out := &anthropicCountRequest{Model: model, System: string(system)}
	for _, m := range msgs {
		switch v := m.(type) {
		case message.ItemUser:
			entry := anthropicCountEntry{Role: "user"}
			for _, c := range v.Content {
				if b := userBlock(c); b != nil {
					entry.Content = append(entry.Content, *b)
				}
			}
			for _, a := range v.Attachments {
				entry.Content = append(entry.Content, anthropicContent{
					Type: "image",
					Source: &anthropicImageSrc{
						Type: "base64", MediaType: a.Mime,
						Data: base64.StdEncoding.EncodeToString(a.Bytes),
					},
				})
			}
			if len(entry.Content) > 0 {
				out.Messages = append(out.Messages, entry)
			}
		case message.ItemAssistant:
			entry := anthropicCountEntry{Role: "assistant"}
			for _, b := range v.Content {
				if b.Text != "" {
					entry.Content = append(entry.Content, anthropicContent{Type: "text", Text: b.Text})
				}
			}
			if len(entry.Content) > 0 {
				out.Messages = append(out.Messages, entry)
			}
		case message.ItemToolCall:
			input := v.Arguments
			if len(input) == 0 {
				input = json.RawMessage(`{}`)
			}
			out.Messages = append(out.Messages, anthropicCountEntry{
				Role: "assistant",
				Content: []anthropicContent{{
					Type: "tool_use", ID: string(v.ID), Name: v.Name, Input: input,
				}},
			})
		case message.ItemToolResult:
			var text strings.Builder
			for _, c := range v.Content {
				text.WriteString(c.Text)
			}
			block := anthropicContent{Type: "tool_result", ToolUseID: string(v.ID), Content: text.String()}
			if v.IsError {
				block.Content = "[error] " + block.Content
			}
			out.Messages = append(out.Messages, anthropicCountEntry{
				Role: "user", Content: []anthropicContent{block},
			})
		case message.ItemSummary:
			if v.Text != "" {
				out.Messages = append(out.Messages, anthropicCountEntry{
					Role: "user", Content: []anthropicContent{{Type: "text", Text: v.Text}},
				})
			}
		}
	}
	return out, nil
}

func userBlock(c message.Content) *anthropicContent {
	switch c.Type {
	case "text":
		if c.Text == "" {
			return nil
		}
		return &anthropicContent{Type: "text", Text: c.Text}
	case "image":
		src := &anthropicImageSrc{Type: "base64", MediaType: c.MediaType,
			Data: base64.StdEncoding.EncodeToString(c.Data)}
		if len(c.Data) == 0 && c.URL != "" {
			src = &anthropicImageSrc{Type: "url", URL: c.URL}
		}
		return &anthropicContent{Type: "image", Source: src}
	default:
		if c.Text == "" {
			return nil
		}
		return &anthropicContent{Type: "text", Text: c.Text}
	}
}
