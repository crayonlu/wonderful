package wfprovider_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/compat"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func registerCompatModel(t *testing.T, id, base string) {
	t.Helper()
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
	wfprovider.RegisterModel(id,
		compat.Chat(id, compat.WithAPIKey("k"), compat.WithBaseURL(base)),
		message.WireOpenAIChatCompletions)
}

// TestRetryableHTTPStatuses verifies 408/429/500/502/503/504/529 all retry and recover.
func TestRetryableHTTPStatuses(t *testing.T) {
	recordBackoff(t)
	for _, status := range []int{408, 429, 500, 502, 503, 504, 529} {
		t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
			p := wftestkit.StartFakeProvider(t,
				wftestkit.StatusStep(status, `{"error":{"message":"transient gateway failure"}}`),
				wftestkit.TextStep(wftestkit.SSEOpenAIText("recovered", "stop", nil)),
			)
			id := fmt.Sprintf("status-%d", status)
			registerCompatModel(t, id, p.BaseURL())
			deltas, err := collectStream(t, userReq(id, 2))
			if err != nil {
				t.Fatalf("status %d did not recover: %v", status, err)
			}
			if p.Hits() != 2 {
				t.Fatalf("hits = %d, want 2", p.Hits())
			}
			var got strings.Builder
			for _, d := range deltas {
				got.WriteString(d.Text)
			}
			if got.String() != "recovered" {
				t.Fatalf("text = %q, want recovered", got.String())
			}
		})
	}
}

// TestRetryOnRawEOFBeforeHeaders verifies plain io.EOF when a gateway drops a
// connection before sending HTTP headers is retried and recovers.
func TestRetryOnRawEOFBeforeHeaders(t *testing.T) {
	recordBackoff(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("response writer does not support Hijacker")
				return
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Errorf("hijack failed: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseChat("after-eof", "stop", nil))
	}))
	defer srv.Close()

	registerCompatModel(t, "m-raw-eof", srv.URL)
	deltas, err := collectStream(t, userReq("m-raw-eof", 2))
	if err != nil {
		t.Fatalf("raw EOF did not recover: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
	var got strings.Builder
	for _, d := range deltas {
		got.WriteString(d.Text)
	}
	if got.String() != "after-eof" {
		t.Fatalf("text = %q, want after-eof", got.String())
	}
}

// TestRetryOnUnexpectedEOFMidStreamBeforeOutput verifies a truncated chunked
// body (io.ErrUnexpectedEOF) before any content is yielded retries cleanly.
func TestRetryOnUnexpectedEOFMidStreamBeforeOutput(t *testing.T) {
	recordBackoff(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("response writer does not support Hijacker")
				return
			}
			conn, buf, err := hj.Hijack()
			if err != nil {
				t.Errorf("hijack failed: %v", err)
				return
			}
			// Valid 200 chunked response headers followed by an incomplete chunk.
			_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n20\r\ndata: {\"id\":\"1\"")
			_ = buf.Flush()
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sseChat("after-unexpected-eof", "stop", nil))
	}))
	defer srv.Close()

	registerCompatModel(t, "m-unexp-eof", srv.URL)
	deltas, err := collectStream(t, userReq("m-unexp-eof", 2))
	if err != nil {
		t.Fatalf("unexpected EOF before output did not recover: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
	var got strings.Builder
	for _, d := range deltas {
		got.WriteString(d.Text)
	}
	if got.String() != "after-unexpected-eof" {
		t.Fatalf("text = %q, want after-unexpected-eof", got.String())
	}
}

// TestInBandSSETransientErrorRetriesAndPermanentFailsFast verifies HTTP 200
// SSE error events retry for transient rate-limit/overload errors before output
// and fail fast for permanent quota errors.
func TestInBandSSETransientErrorRetriesAndPermanentFailsFast(t *testing.T) {
	recordBackoff(t)

	t.Run("transient_rate_limit_retries", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.TextStep("data: {\"error\":{\"message\":\"Too many requests\",\"code\":\"free_campaign_global_limit\"}}\n\n"),
			wftestkit.TextStep(wftestkit.SSEOpenAIText("ok-after-sse-rl", "stop", nil)),
		)
		registerCompatModel(t, "sse-rl", p.BaseURL())
		deltas, err := collectStream(t, userReq("sse-rl", 2))
		if err != nil {
			t.Fatalf("in-band transient SSE error did not recover: %v", err)
		}
		if p.Hits() != 2 {
			t.Fatalf("hits = %d, want 2", p.Hits())
		}
		var got strings.Builder
		for _, d := range deltas {
			got.WriteString(d.Text)
		}
		if got.String() != "ok-after-sse-rl" {
			t.Fatalf("text = %q", got.String())
		}
	})

	t.Run("transient_overloaded_retries", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.TextStep("data: {\"error\":{\"message\":\"Server overloaded, please try again\"}}\n\n"),
			wftestkit.TextStep(wftestkit.SSEOpenAIText("ok-after-overload", "stop", nil)),
		)
		registerCompatModel(t, "sse-overload", p.BaseURL())
		_, err := collectStream(t, userReq("sse-overload", 2))
		if err != nil {
			t.Fatalf("in-band overloaded SSE error did not recover: %v", err)
		}
		if p.Hits() != 2 {
			t.Fatalf("hits = %d, want 2", p.Hits())
		}
	})

	t.Run("permanent_quota_fails_fast", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.TextStep("data: {\"type\":\"error\",\"error\":{\"code\":\"insufficient_quota\",\"message\":\"Quota exceeded\"}}\n\n"),
			wftestkit.TextStep(wftestkit.SSEOpenAIText("never", "stop", nil)),
		)
		registerCompatModel(t, "sse-quota", p.BaseURL())
		_, err := collectStream(t, userReq("sse-quota", 3))
		if wfcore.CodeOf(err) != wfcore.WF2001 {
			t.Fatalf("code = %v (%v), want WF2001", wfcore.CodeOf(err), err)
		}
		if p.Hits() != 1 {
			t.Fatalf("hits = %d, want 1", p.Hits())
		}
	})
}

// TestContextOverflowFailsFastWithoutRetry verifies ContextOverflowError is
// never retried and maps to WF2003.
func TestContextOverflowFailsFastWithoutRetry(t *testing.T) {
	recordBackoff(t)
	p := wftestkit.StartFakeProvider(t,
		wftestkit.StatusStep(400, `{"error":{"message":"This model's maximum context length is 8192 tokens, prompt is too long"}}`),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("never", "stop", nil)),
	)
	registerCompatModel(t, "ctx-overflow", p.BaseURL())
	_, err := collectStream(t, userReq("ctx-overflow", 3))
	if wfcore.CodeOf(err) != wfcore.WF2003 {
		t.Fatalf("code = %v (%v), want WF2003", wfcore.CodeOf(err), err)
	}
	if p.Hits() != 1 {
		t.Fatalf("hits = %d, want 1 (must not retry overflow)", p.Hits())
	}
}

// TestRetryAfterFractionalAndOverflowCap verifies fractional Retry-After values
// are honored and huge Retry-After / Retry-After-Ms values cap at 30s without
// int64 overflow.
func TestRetryAfterFractionalAndOverflowCap(t *testing.T) {
	waits := recordBackoff(t)
	rl := `{"error":{"message":"slow down","code":"rate_limit_exceeded"}}`
	p := wftestkit.StartFakeProvider(t,
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After": "1.5"}, Body: &rl},
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After": "9999999999999"}, Body: &rl},
		wftestkit.Step{Status: 429, Headers: map[string]string{"Retry-After-Ms": "9999999999999999"}, Body: &rl},
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
	)
	registerCompatModel(t, "retry-cap", p.BaseURL())
	if _, err := collectStream(t, userReq("retry-cap", 4)); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{1500 * time.Millisecond, 30 * time.Second, 30 * time.Second}
	if len(*waits) != len(want) {
		t.Fatalf("waits = %v, want %v", *waits, want)
	}
	for i, w := range want {
		if (*waits)[i] != w {
			t.Fatalf("wait[%d] = %s, want %s", i, (*waits)[i], w)
		}
	}
}

// TestExponentialBackoffJitterBounds verifies 5xx and 429 fallback schedules
// stay within their jittered exponential windows.
func TestExponentialBackoffJitterBounds(t *testing.T) {
	t.Run("5xx_schedule", func(t *testing.T) {
		waits := recordBackoff(t)
		p := wftestkit.StartFakeProvider(t,
			wftestkit.StatusStep(503, `{"error":{"message":"down"}}`),
			wftestkit.StatusStep(503, `{"error":{"message":"down"}}`),
			wftestkit.StatusStep(503, `{"error":{"message":"down"}}`),
			wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
		)
		registerCompatModel(t, "jitter-5xx", p.BaseURL())
		if _, err := collectStream(t, userReq("jitter-5xx", 3)); err != nil {
			t.Fatal(err)
		}
		bases := []time.Duration{500 * time.Millisecond, 1 * time.Second, 2 * time.Second}
		if len(*waits) != len(bases) {
			t.Fatalf("waits = %v, want %d entries", *waits, len(bases))
		}
		for i, base := range bases {
			lo := time.Duration(float64(base) * 0.75)
			hi := time.Duration(float64(base) * 1.25)
			if (*waits)[i] < lo || (*waits)[i] > hi {
				t.Fatalf("wait[%d] = %s outside [%s, %s]", i, (*waits)[i], lo, hi)
			}
		}
	})

	t.Run("429_schedule", func(t *testing.T) {
		waits := recordBackoff(t)
		p := wftestkit.StartFakeProvider(t,
			wftestkit.StatusStep(429, `{"error":{"message":"rate limit","code":"rate_limit_exceeded"}}`),
			wftestkit.StatusStep(429, `{"error":{"message":"rate limit","code":"rate_limit_exceeded"}}`),
			wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)),
		)
		registerCompatModel(t, "jitter-429", p.BaseURL())
		if _, err := collectStream(t, userReq("jitter-429", 2)); err != nil {
			t.Fatal(err)
		}
		bases := []time.Duration{1 * time.Second, 2 * time.Second}
		if len(*waits) != len(bases) {
			t.Fatalf("waits = %v, want %d entries", *waits, len(bases))
		}
		for i, base := range bases {
			lo := time.Duration(float64(base) * 0.75)
			hi := time.Duration(float64(base) * 1.25)
			if (*waits)[i] < lo || (*waits)[i] > hi {
				t.Fatalf("wait[%d] = %s outside [%s, %s]", i, (*waits)[i], lo, hi)
			}
		}
	})
}

// TestStrictContextCancellationPreservesCause verifies context.Canceled is
// respected immediately before request, during backoff, and mid-stream without
// losing errors.Is(err, context.Canceled) or WF2002.
func TestStrictContextCancellationPreservesCause(t *testing.T) {
	t.Run("pre_canceled_makes_zero_hits", func(t *testing.T) {
		p := wftestkit.StartFakeProvider(t,
			wftestkit.TextStep(wftestkit.SSEOpenAIText("should-not-run", "stop", nil)),
		)
		registerCompatModel(t, "pre-cancel", p.BaseURL())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := providerStream().Stream(ctx, userReq("pre-cancel", 3))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want errors.Is(context.Canceled)", err)
		}
		if wfcore.CodeOf(err) != wfcore.WF2002 {
			t.Fatalf("code = %v, want WF2002", wfcore.CodeOf(err))
		}
		if p.Hits() != 0 {
			t.Fatalf("hits = %d, want 0", p.Hits())
		}
	})

	t.Run("canceled_during_backoff_reports_canceled", func(t *testing.T) {
		entered := make(chan struct{}, 1)
		restore := wfprovider.SetBackoffForTest(func(ctx context.Context, _ time.Duration) error {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return ctx.Err()
		})
		t.Cleanup(restore)

		p := wftestkit.StartFakeProvider(t,
			wftestkit.StatusStep(429, `{"error":{"message":"slow down","code":"rate_limit_exceeded"}}`),
			wftestkit.TextStep(wftestkit.SSEOpenAIText("late", "stop", nil)),
		)
		registerCompatModel(t, "backoff-cancel", p.BaseURL())
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, err := providerStream().Stream(ctx, userReq("backoff-cancel", 3))
			errCh <- err
		}()
		select {
		case <-entered:
			cancel()
		case <-time.After(2 * time.Second):
			t.Fatal("backoff never started")
		}
		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want errors.Is(context.Canceled)", err)
			}
			if wfcore.CodeOf(err) != wfcore.WF2002 {
				t.Fatalf("code = %v, want WF2002", wfcore.CodeOf(err))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Stream did not abort on context cancellation")
		}
	})

	t.Run("canceled_mid_stream_unblocks_next", func(t *testing.T) {
		wfprovider.ResetModelsForTest()
		t.Cleanup(wfprovider.ResetModelsForTest)
		block := make(chan struct{})
		t.Cleanup(func() { close(block) })
		wfprovider.RegisterModel("stalled-lm", &stubLanguageModel{
			streamFn: func(ctx context.Context, _ provider.GenerateParams) (*provider.StreamResult, error) {
				ch := make(chan provider.StreamChunk)
				go func() {
					defer close(ch)
					<-block
				}()
				return &provider.StreamResult{Stream: ch}, nil
			},
		}, message.WireOpenAIChatCompletions)

		ctx, cancel := context.WithCancel(context.Background())
		st, err := providerStream().Stream(ctx, userReq("stalled-lm", 2))
		if err != nil {
			t.Fatal(err)
		}
		errCh := make(chan error, 1)
		go func() {
			_, _, nerr := st.Next()
			errCh <- nerr
		}()
		cancel()
		select {
		case nerr := <-errCh:
			if !errors.Is(nerr, context.Canceled) {
				t.Fatalf("Next err = %v, want errors.Is(context.Canceled)", nerr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Next hung after context cancellation")
		}
	})
}

// TestPrematureChannelCloseWithoutFinish verifies a provider stream closing
// cleanly without ChunkFinish retries before output and surfaces WF2004 after.
func TestPrematureChannelCloseWithoutFinish(t *testing.T) {
	recordBackoff(t)

	t.Run("retries_before_output", func(t *testing.T) {
		wfprovider.ResetModelsForTest()
		t.Cleanup(wfprovider.ResetModelsForTest)
		var calls atomic.Int32
		wfprovider.RegisterModel("premature-retry", &stubLanguageModel{
			streamFn: func(_ context.Context, _ provider.GenerateParams) (*provider.StreamResult, error) {
				ch := make(chan provider.StreamChunk, 4)
				if calls.Add(1) == 1 {
					close(ch)
					return &provider.StreamResult{Stream: ch}, nil
				}
				ch <- provider.StreamChunk{Type: provider.ChunkText, Text: "ok"}
				ch <- provider.StreamChunk{Type: provider.ChunkFinish, FinishReason: provider.FinishStop}
				close(ch)
				return &provider.StreamResult{Stream: ch}, nil
			},
		}, message.WireOpenAIChatCompletions)

		deltas, err := collectStream(t, userReq("premature-retry", 2))
		if err != nil {
			t.Fatalf("premature close before output did not recover: %v", err)
		}
		if calls.Load() != 2 {
			t.Fatalf("calls = %d, want 2", calls.Load())
		}
		if len(deltas) == 0 || deltas[0].Text != "ok" {
			t.Fatalf("deltas = %+v", deltas)
		}
	})

	t.Run("wf2004_after_output_no_replay", func(t *testing.T) {
		wfprovider.ResetModelsForTest()
		t.Cleanup(wfprovider.ResetModelsForTest)
		var calls atomic.Int32
		wfprovider.RegisterModel("premature-after", &stubLanguageModel{
			streamFn: func(_ context.Context, _ provider.GenerateParams) (*provider.StreamResult, error) {
				calls.Add(1)
				ch := make(chan provider.StreamChunk, 2)
				ch <- provider.StreamChunk{Type: provider.ChunkText, Text: "half"}
				close(ch)
				return &provider.StreamResult{Stream: ch}, nil
			},
		}, message.WireOpenAIChatCompletions)

		_, err := collectStream(t, userReq("premature-after", 2))
		if wfcore.CodeOf(err) != wfcore.WF2004 {
			t.Fatalf("code = %v (%v), want WF2004", wfcore.CodeOf(err), err)
		}
		if calls.Load() != 1 {
			t.Fatalf("calls = %d, want 1 (must not replay after output)", calls.Load())
		}
	})
}

// TestOpenAICompatToolCallArgNormalization verifies real-world OpenAI-compat
// tool call argument quirks (whitespace, BOM, null, double-encoded string,
// markdown fences, placeholder/duplicate objects) while keeping genuinely
// malformed JSON uncollapsed.
func TestOpenAICompatToolCallArgNormalization(t *testing.T) {
	cases := []struct {
		name     string
		toolName string
		rawArgs  string
		wantJSON string // exact JSON expected when wantRaw == false
		wantRaw  bool   // true when malformed JSON must stay JSON-string-encoded
	}{
		{
			name:     "empty_arguments",
			toolName: "pwd",
			rawArgs:  "",
			wantJSON: `{}`,
		},
		{
			name:     "whitespace_only",
			toolName: "pwd",
			rawArgs:  "  \n\t\r ",
			wantJSON: `{}`,
		},
		{
			name:     "null_arguments",
			toolName: "pwd",
			rawArgs:  "null",
			wantJSON: `{}`,
		},
		{
			name:     "empty_json_string",
			toolName: "pwd",
			rawArgs:  `""`,
			wantJSON: `{}`,
		},
		{
			name:     "bom_and_trailing_whitespace",
			toolName: "  read  ",
			rawArgs:  "\ufeff  {\"path\":\"a.go\"} \r\n\t ",
			wantJSON: `{"path":"a.go"}`,
		},
		{
			name:     "double_encoded_object_string",
			toolName: "read",
			rawArgs:  `"{\"path\":\"a.go\"}"`,
			wantJSON: `{"path":"a.go"}`,
		},
		{
			name:     "markdown_fenced_object",
			toolName: "read",
			rawArgs:  "```json\n{\"path\":\"a.go\"}\n```",
			wantJSON: `{"path":"a.go"}`,
		},
		{
			name:     "placeholder_empty_object_then_real_object",
			toolName: "read",
			rawArgs:  `{}{"path":"a.go"}`,
			wantJSON: `{"path":"a.go"}`,
		},
		{
			name:     "duplicated_identical_object",
			toolName: "read",
			rawArgs:  `{"path":"a.go"}{"path":"a.go"}`,
			wantJSON: `{"path":"a.go"}`,
		},
		{
			name:     "distinct_concatenated_objects_stay_malformed",
			toolName: "read",
			rawArgs:  `{"path":"a.go"}{"path":"b.go"}`,
			wantRaw:  true,
		},
		{
			name:     "truncated_json_stays_malformed",
			toolName: "write",
			rawArgs:  `{"path":`,
			wantRaw:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encodedName, _ := json.Marshal(tc.toolName)
			encodedArgs, _ := json.Marshal(tc.rawArgs)
			sse := fmt.Sprintf(
				"data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":%s,\"arguments\":%s}}]}}]}\n\n"+
					"data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n"+
					"data: [DONE]\n\n",
				encodedName, encodedArgs,
			)
			srv := sseServer(t, sse)
			id := "norm-" + tc.name
			registerCompatModel(t, id, srv.URL)

			deltas, err := collectStream(t, userReq(id, 0))
			if err != nil {
				t.Fatalf("collectStream: %v", err)
			}
			var got *message.ItemToolCall
			for _, d := range deltas {
				if d.ToolCall != nil {
					got = d.ToolCall
				}
			}
			if got == nil {
				t.Fatal("expected tool call delta")
			}
			if got.Name != strings.TrimSpace(tc.toolName) {
				t.Fatalf("tool name = %q, want %q", got.Name, strings.TrimSpace(tc.toolName))
			}
			if !json.Valid(got.Arguments) {
				t.Fatalf("arguments not valid JSON: %s", got.Arguments)
			}
			if tc.wantRaw {
				var s string
				if err := json.Unmarshal(got.Arguments, &s); err != nil {
					t.Fatalf("malformed args should be JSON string, got %s (%v)", got.Arguments, err)
				}
				if s != strings.TrimSpace(tc.rawArgs) {
					t.Fatalf("raw malformed string = %q, want %q", s, strings.TrimSpace(tc.rawArgs))
				}
				return
			}
			if !bytes.Equal(got.Arguments, []byte(tc.wantJSON)) {
				t.Fatalf("arguments = %s, want %s", got.Arguments, tc.wantJSON)
			}
		})
	}
}

type stubLanguageModel struct {
	streamFn func(context.Context, provider.GenerateParams) (*provider.StreamResult, error)
}

func (s *stubLanguageModel) ModelID() string { return "stub" }
func (s *stubLanguageModel) DoGenerate(context.Context, provider.GenerateParams) (*provider.GenerateResult, error) {
	return nil, errors.New("not implemented")
}
func (s *stubLanguageModel) DoStream(ctx context.Context, p provider.GenerateParams) (*provider.StreamResult, error) {
	return s.streamFn(ctx, p)
}
