package wfprovider_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/zendev-sh/goai/provider"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// TestWireFixtures is AC-2 of issue 0106 (BF-0103-LIVE13): every wire family
// goai speaks has a fake fixture that exercises the real Configure -> model ->
// Stream path and asserts canonical text and normalized usage.
func TestWireFixtures(t *testing.T) {
	store := mapStore{m: map[wfcore.CredentialRef]string{
		"shared/key": "test-key", "shared/access": "AKIAEXAMPLE", "shared/secret": "secret",
	}}
	cases := []struct {
		name    string
		kind    string
		model   string
		wire    message.WireFormat
		options map[string]any
		secrets map[string]string
		ct      string
		body    string
	}{
		{
			name: "openai-completions", kind: "openai", wire: message.WireOpenAIChatCompletions,
			ct: "text/event-stream", body: sseChat("pong", "stop", &provider.Usage{InputTokens: 5, OutputTokens: 1, TotalTokens: 6}),
		},
		{
			name: "openai-responses", kind: "openai", wire: message.WireOpenAIResponses,
			ct: "text/event-stream",
			body: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"pong\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-5\",\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n",
		},
		{
			name: "azure-openai-responses", kind: "azure", model: "gpt-4o", wire: message.WireAzureOpenAIResponses,
			ct: "text/event-stream",
			body: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"pong\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-5\",\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n",
		},
		{
			name: "openai-codex-responses", kind: "openai", wire: message.WireOpenAICodexResponses,
			ct: "text/event-stream",
			body: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"pong\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-5\",\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n",
		},
		{
			name: "anthropic-messages", kind: "anthropic", wire: message.WireAnthropicMessages,
			ct: "text/event-stream",
			body: "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude\",\"usage\":{\"input_tokens\":5,\"cache_read_input_tokens\":0}}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"pong\"}}\n\n" +
				"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
				"data: {\"type\":\"message_stop\"}\n\n",
		},
		{
			name: "bedrock-converse-stream", kind: "bedrock", wire: message.WireBedrockConverse,
			options: map[string]any{"region": "us-east-1"},
			secrets: map[string]string{"access_key": "shared/access", "secret_key": "shared/secret"},
			ct:      "application/vnd.amazon.eventstream",
			body: string(eventStreamFrame("contentBlockDelta", []byte(`{"contentBlockIndex":0,"delta":{"text":"pong"}}`))) +
				string(eventStreamFrame("messageStop", []byte(`{"stopReason":"end_turn"}`))) +
				string(eventStreamFrame("metadata", []byte(`{"usage":{"inputTokens":5,"outputTokens":1,"totalTokens":6}}`))),
		},
		{
			name: "google-generative-ai", kind: "google", wire: message.WireGoogleGenerativeAI,
			ct:   "text/event-stream",
			body: "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"pong\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":5,\"candidatesTokenCount\":1}}\n\n",
		},
		{
			name: "google-vertex", kind: "vertex", wire: message.WireGoogleVertex,
			ct: "text/event-stream",
			body: "data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"index\":0}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"index\":0,\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1}}\n\n",
		},
		{
			name: "google-interactions", kind: "google", wire: message.WireGoogleInteractions,
			ct: "text/event-stream",
			body: "event: step.start\ndata: {\"event_type\":\"step.start\",\"index\":0,\"step\":{\"type\":\"model_output\"}}\n\n" +
				"event: step.delta\ndata: {\"event_type\":\"step.delta\",\"index\":0,\"delta\":{\"type\":\"text\",\"text\":\"pong\"}}\n\n" +
				"event: step.stop\ndata: {\"event_type\":\"step.stop\",\"index\":0}\n\n" +
				"event: interaction.completed\ndata: {\"event_type\":\"interaction.completed\",\"interaction\":{\"status\":\"completed\",\"usage\":{\"total_tokens\":6,\"total_input_tokens\":5,\"total_cached_tokens\":0,\"total_output_tokens\":1,\"total_thought_tokens\":0}}}\n\n",
		},
		{
			name: "mistral-conversations", kind: "mistral", wire: message.WireMistralConversations,
			ct: "text/event-stream", body: sseChat("pong", "stop", &provider.Usage{InputTokens: 5, OutputTokens: 1, TotalTokens: 6}),
		},
		{
			name: "pi-messages", kind: "compat", wire: message.WirePiMessages,
			ct: "text/event-stream",
			body: "data: {\"type\":\"text_start\",\"contentIndex\":0}\n\n" +
				"data: {\"type\":\"text_delta\",\"contentIndex\":0,\"delta\":\"pong\"}\n\n" +
				"data: {\"type\":\"text_end\",\"contentIndex\":0,\"content\":\"pong\"}\n\n" +
				"data: {\"type\":\"done\",\"reason\":\"stop\",\"usage\":{\"input\":5,\"output\":1,\"cacheRead\":0,\"cacheWrite\":0,\"totalTokens\":6}}\n\n",
		},
		{
			name: "ollama-chat", kind: "ollama", wire: message.WireOllamaChat,
			ct:   "application/x-ndjson",
			body: `{"model":"m","message":{"role":"assistant","content":"pong"},"done":true,"done_reason":"stop","prompt_eval_count":5,"eval_count":1}` + "\n",
		},
		{
			name: "cohere-v2", kind: "cohere", wire: message.WireCohereV2,
			ct: "text/event-stream",
			body: "data: {\"type\":\"content-delta\",\"delta\":{\"message\":{\"content\":{\"text\":\"pong\"}}}}\n\n" +
				"data: {\"type\":\"message-end\",\"finish_reason\":\"COMPLETE\",\"usage\":{\"tokens\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n",
		},
	}
	if len(cases) != len(message.AllWireFormats()) {
		t.Fatalf("fixture count = %d, want %d (one per wire family)", len(cases), len(message.AllWireFormats()))
	}
	seen := map[message.WireFormat]bool{}
	for _, tc := range cases {
		if seen[tc.wire] {
			t.Fatalf("duplicate fixture for %s", tc.wire)
		}
		seen[tc.wire] = true
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var reqBody string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				reqBody = string(b)
				mu.Unlock()
				w.Header().Set("Content-Type", tc.ct)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()

			wfprovider.ResetModelsForTest()
			t.Cleanup(wfprovider.ResetModelsForTest)
			modelID := tc.model
			if modelID == "" {
				modelID = "fixture/" + tc.name
			}
			cfg := &wfprovider.ProviderConfig{Providers: map[string]wfprovider.ProviderSpec{
				"fixture": {
					Name: "fixture", Kind: tc.kind, Model: modelID, BaseURL: srv.URL,
					Wire: tc.wire, Credential: "shared/key", Options: tc.options, Secrets: tc.secrets,
				},
			}}
			if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
				t.Fatalf("configure %s: %v", tc.name, err)
			}
			sys, proj := messageFixture(t)
			stream, err := providerStream().Stream(context.Background(), &wfcore.Request{
				Model: modelID, WireFormat: tc.wire, System: sys.Bytes(), Messages: proj.Messages(), MaxRetries: 0,
			})
			if err != nil {
				t.Fatalf("stream %s: %v", tc.name, err)
			}
			var text strings.Builder
			var finish message.StopReason
			var usage *wfcore.Usage
			for {
				d, ok, err := stream.Next()
				if err != nil {
					t.Fatalf("next %s: %v", tc.name, err)
				}
				if !ok {
					break
				}
				text.WriteString(d.Text)
				if d.FinishReason != "" {
					finish = d.FinishReason
				}
				if d.Usage != nil {
					usage = d.Usage
				}
			}
			if text.String() != "pong" {
				t.Fatalf("text = %q, want pong", text.String())
			}
			if finish != message.StopEndTurn {
				t.Fatalf("finish = %s, want end_turn", finish)
			}
			if usage == nil || usage.InputTokens != 5 || usage.OutputTokens != 1 || usage.TotalTokens < 6 {
				t.Fatalf("usage = %+v, want input 5 / output 1 / total >= 6", usage)
			}
			mu.Lock()
			got := reqBody
			mu.Unlock()
			if !strings.Contains(got, "Say exactly: pong") {
				t.Fatalf("canonical user message missing from request: %s", got)
			}
		})
	}
}

// eventStreamFrame builds one AWS EventStream binary frame for the Bedrock
// fixture (prelude CRC + headers + payload + message CRC).
func eventStreamFrame(eventType string, payload []byte) []byte {
	header := func(name, value string) []byte {
		var b bytes.Buffer
		b.WriteByte(byte(len(name)))
		b.WriteString(name)
		b.WriteByte(7) // string header
		_ = binary.Write(&b, binary.BigEndian, uint16(len(value)))
		b.WriteString(value)
		return b.Bytes()
	}
	var headers []byte
	headers = append(headers, header(":message-type", "event")...)
	headers = append(headers, header(":event-type", eventType)...)
	headers = append(headers, header(":content-type", "application/json")...)
	totalLen := uint32(12 + len(headers) + len(payload) + 4)
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, totalLen)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(headers)))
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(buf.Bytes()))
	buf.Write(headers)
	buf.Write(payload)
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(buf.Bytes()))
	return buf.Bytes()
}
