package wftestkit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// StartAnthropicGateway stands up a local HTTP gateway that speaks Anthropic's
// Messages and count_tokens wire while forwarding to an OpenAI-compatible
// upstream (qiniu/conatus-free in our live verification). It lets the real
// wfprovider.CountTokens path be exercised without an Anthropic API key.
//
// No secret is logged or returned: upstreamKey is only used as a Bearer token
// on the outbound request.
func StartAnthropicGateway(t testing.TB, upstreamBase, upstreamKey string) *httptest.Server {
	t.Helper()
	base := strings.TrimRight(upstreamBase, "/")
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var in struct {
			Model     string            `json:"model"`
			System    json.RawMessage   `json:"system"`
			Messages  []json.RawMessage `json:"messages"`
			MaxTokens int               `json:"max_tokens"`
			Stream    bool              `json:"stream"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		openaiMsgs, err := anthropicToOpenAIMessages(in.System, in.Messages)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1/messages/count_tokens":
			// Count the exact prompt by asking upstream for one completion
			// token and reading its prompt_tokens usage.
			count, err := upstreamPromptTokens(r, base, upstreamKey, in.Model, openaiMsgs)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"input_tokens": count})

		case "/v1/messages":
			// Anthropic's stream protocol carries input_tokens on
			// message_start, so obtain the exact prompt count first.
			promptCount, err := upstreamPromptTokens(r, base, upstreamKey, in.Model, openaiMsgs)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			maxTokens := in.MaxTokens
			if maxTokens <= 0 {
				maxTokens = 256
			}
			body, _ := json.Marshal(map[string]any{
				"model": in.Model, "messages": openaiMsgs, "max_tokens": maxTokens, "stream": true,
			})
			resp, err := postOpenAI(r, base+"/chat/completions", upstreamKey, body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			w.Header().Set("Content-Type", "text/event-stream")
			translateOpenAISSE(w, resp.Body, in.Model, promptCount)

		default:
			http.NotFound(w, r)
		}
	}))
}

// upstreamPromptTokens asks an OpenAI-compatible upstream for one token and
// returns its prompt_tokens count (the exact prompt size for count_tokens).
func upstreamPromptTokens(r *http.Request, base, key, model string, msgs []map[string]any) (int, error) {
	body, _ := json.Marshal(map[string]any{
		"model": model, "messages": msgs, "max_tokens": 1, "stream": false,
	})
	// Free-tier gateways may rate-limit rapid back-to-back calls; the count
	// endpoint is cheap and idempotent, so retry 429/5xx with backoff.
	for attempt := 0; attempt < 5; attempt++ {
		resp, err := postOpenAI(r, base+"/chat/completions", key, body)
		if err != nil {
			return 0, err
		}
		var out struct {
			Usage struct {
				PromptTokens int `json:"prompt_tokens"`
			} `json:"usage"`
			Error any `json:"error"`
		}
		decErr := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out)
		_ = resp.Body.Close()
		if decErr == nil && resp.StatusCode == http.StatusOK && out.Error == nil && out.Usage.PromptTokens > 0 {
			return out.Usage.PromptTokens, nil
		}
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			return 0, fmt.Errorf("upstream prompt count failed (status %d)", resp.StatusCode)
		}
		select {
		case <-r.Context().Done():
			return 0, r.Context().Err()
		case <-time.After(time.Duration(attempt+1) * 3 * time.Second):
		}
	}
	return 0, fmt.Errorf("upstream prompt count exhausted retries")
}

func postOpenAI(r *http.Request, url, key string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{}
	return client.Do(req)
}

func anthropicToOpenAIMessages(system json.RawMessage, msgs []json.RawMessage) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(msgs)+1)
	if text := anthropicText(system); text != "" {
		out = append(out, map[string]any{"role": "system", "content": text})
	}
	for _, raw := range msgs {
		var m struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"role": m.Role, "content": anthropicText(m.Content)})
	}
	return out, nil
}

func anthropicText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		parts := make([]string, 0, len(blocks))
		for _, b := range blocks {
			if b.Type == "text" && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func translateOpenAISSE(w http.ResponseWriter, body io.Reader, model string, promptTokens int) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	started := false
	block := -1
	flusher, _ := w.(http.Flusher)
	emit := func(event map[string]any) {
		b, _ := json.Marshal(event)
		ev, _ := event["type"].(string)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev, b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	closeBlock := func() {
		if block >= 0 {
			emit(map[string]any{"type": "content_block_stop", "index": block})
			block = -1
		}
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		if !started {
			started = true
			emit(map[string]any{
				"type": "message_start",
				"message": map[string]any{
					"id": "gw_anthropic_1", "type": "message", "role": "assistant",
					"model": model, "content": []any{}, "stop_reason": nil,
					"usage": map[string]any{"input_tokens": promptTokens, "output_tokens": 0},
				},
			})
		}
		for _, c := range chunk.Choices {
			reasoning := c.Delta.ReasoningContent
			text := c.Delta.Content
			if reasoning != "" {
				if block != 0 {
					closeBlock()
					block = 0
					emit(map[string]any{"type": "content_block_start", "index": 0,
						"content_block": map[string]any{"type": "thinking", "thinking": ""}})
				}
				emit(map[string]any{"type": "content_block_delta", "index": 0,
					"delta": map[string]any{"type": "thinking_delta", "thinking": reasoning}})
			}
			if text != "" {
				if block != 1 {
					closeBlock()
					block = 1
					emit(map[string]any{"type": "content_block_start", "index": 1,
						"content_block": map[string]any{"type": "text", "text": ""}})
				}
				emit(map[string]any{"type": "content_block_delta", "index": 1,
					"delta": map[string]any{"type": "text_delta", "text": text}})
			}
			if c.FinishReason != "" {
				closeBlock()
				emit(map[string]any{
					"type":  "message_delta",
					"delta": map[string]any{"stop_reason": "end_turn"},
					"usage": map[string]any{"output_tokens": chunk.Usage.CompletionTokens, "input_tokens": promptTokens},
				})
				emit(map[string]any{"type": "message_stop"})
				fmt.Fprint(w, "data: [DONE]\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				return
			}
		}
	}
	if started {
		closeBlock()
		emit(map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"},
			"usage": map[string]any{"output_tokens": 0, "input_tokens": promptTokens}})
		emit(map[string]any{"type": "message_stop"})
	}
}
