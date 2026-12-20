// Package wfprovider implements the unified `provider.goai` plugin (issue 0103).
// It wraps github.com/zendev-sh/goai's provider.LanguageModel and exposes the
// single wfcore.Provider seam; no wire/SSE/retry/usage code is written here.
package wfprovider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/provider"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// PluginID is the built-in provider plugin id.
const PluginID wfcore.PluginID = "provider.goai"

// goaiModel binds a model id to its goai language model and wire family.
type goaiModel struct {
	lm   provider.LanguageModel
	wire message.WireFormat
}

var (
	modelMu       sync.RWMutex
	modelRegistry = map[string]goaiModel{}
)

// RegisterModel registers a model for the provider.goai plugin. 0002 config will
// call this; tests and the live harness call it directly.
func RegisterModel(id string, lm provider.LanguageModel, wire message.WireFormat) {
	modelMu.Lock()
	defer modelMu.Unlock()
	modelRegistry[id] = goaiModel{lm: lm, wire: wire}
}

// ResetModelsForTest clears the model registry (tests only).
func ResetModelsForTest() {
	modelMu.Lock()
	defer modelMu.Unlock()
	modelRegistry = map[string]goaiModel{}
}

func lookupModel(id string) (goaiModel, bool) {
	modelMu.RLock()
	defer modelMu.RUnlock()
	gm, ok := modelRegistry[id]
	return gm, ok
}

// goaiProvider is the one unified Provider plugin.
type goaiProvider struct{}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{
				ID: PluginID, Version: "0.0.0", Kind: wfcore.KindProvider,
				RequiresOptional: []wfcore.PluginID{"credentials.file"},
				ABI:              wfcore.PluginABI,
			}
		},
		New: func() wfcore.Plugin { return &goaiProvider{} },
	})
}

// New builds the provider.goai plugin instance (for tests / manual registration).
func New() wfcore.Plugin { return &goaiProvider{} }

func (p *goaiProvider) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindProvider,
		RequiresOptional: []wfcore.PluginID{"credentials.file"},
		ABI:              wfcore.PluginABI,
	}
}

func (p *goaiProvider) Init(cx *wfcore.PluginCtx) error {
	store, _ := wfcore.Get[wfcore.CredentialStore](cx)
	if err := InitFromEnv(context.Background(), store); err != nil {
		return err
	}
	wfcore.Provide[wfcore.Provider](cx, p)
	return nil
}
func (p *goaiProvider) Shutdown() {}

// Stream maps canonical -> goai, streams, and maps goai chunks -> canonical.
func (p *goaiProvider) Stream(ctx context.Context, req *wfcore.Request) (wfcore.Stream, error) {
	if req == nil {
		return nil, errProvider(wfcore.WF2006, "nil request")
	}
	if _, retired := IsRetired(req.Model); retired {
		return nil, errProvider(wfcore.WF2005, "model is retired: "+req.Model)
	}
	gm, ok := lookupModel(req.Model)
	if !ok {
		return nil, errProvider(wfcore.WF2006, "unknown model "+req.Model)
	}
	wire := req.WireFormat
	if wire == "" {
		wire = gm.wire
	}
	if !knownWire(wire) {
		return nil, errProvider(wfcore.WF2006, "unknown wire format "+string(wire))
	}
	if wire != gm.wire {
		return nil, errProvider(wfcore.WF2006, "wire "+string(wire)+" does not match model wire "+string(gm.wire))
	}
	wireMsgs, err := message.ToGoAIMessages(req.Messages)
	if err != nil {
		return nil, errProvider(wfcore.WF2003, "argument repair: "+err.Error())
	}
	opts := []goai.Option{
		goai.WithSystem(string(req.System)),
		goai.WithMessages(wireMsgs...),
		goai.WithProviderOptions(wireOptions(wire)),
		goai.WithMaxRetries(req.MaxRetries),
	}
	if req.MaxOutputTokens > 0 {
		opts = append(opts, goai.WithMaxOutputTokens(req.MaxOutputTokens))
	}
	stream, err := goai.StreamText(ctx, gm.lm, opts...)
	if err != nil {
		return nil, mapProviderError(err)
	}
	return &goaiStream{stream: stream}, nil
}

// WireSupported reports whether the provider.goai plugin knows a wire family.
func WireSupported(w message.WireFormat) bool { return knownWire(w) }

func knownWire(w message.WireFormat) bool {
	for _, x := range message.AllWireFormats() {
		if x == w {
			return true
		}
	}
	return false
}

func wireOptions(w message.WireFormat) map[string]any {
	// qiniu/conatus-free and other OpenAI-compatible vendors speak chat completions.
	if w == message.WireOpenAIChatCompletions || w == message.WireOpenAICompatible {
		return map[string]any{"useResponsesAPI": false}
	}
	return nil
}

type goaiStream struct {
	stream *goai.TextStream
	done   bool
}

func (s *goaiStream) Next() (wfcore.Delta, bool, error) {
	if s.done {
		return wfcore.Delta{}, false, nil
	}
	for ch := range s.stream.Stream() {
		switch ch.Type {
		case provider.ChunkText:
			return wfcore.Delta{Text: ch.Text}, true, nil
		case provider.ChunkReasoning:
			return wfcore.Delta{Reasoning: ch.Text}, true, nil
		case provider.ChunkToolCall:
			d := wfcore.Delta{}
			if ch.ToolCallID != "" {
				var args json.RawMessage
				if ch.ToolInput != "" {
					_ = json.Unmarshal([]byte(ch.ToolInput), &args)
				}
				d.ToolCall = &message.ItemToolCall{
					ID:        message.ToolCallID(ch.ToolCallID),
					Name:      ch.ToolName,
					Arguments: args,
					Gen:       1,
				}
			}
			return d, true, nil
		case provider.ChunkFinish:
			d := wfcore.Delta{FinishReason: mapStop(ch.FinishReason), Usage: mapUsage(ch.Usage)}
			return d, true, nil
		case provider.ChunkError:
			s.done = true
			return wfcore.Delta{}, false, mapProviderError(ch.Error)
		default:
			// skip control chunks (tool-call deltas, step boundaries)
			continue
		}
	}
	s.done = true
	if err := s.stream.Err(); err != nil {
		return wfcore.Delta{}, false, mapProviderError(err)
	}
	return wfcore.Delta{}, false, nil
}

func mapStop(r provider.FinishReason) message.StopReason {
	switch r {
	case provider.FinishToolCalls:
		return message.StopToolUse
	case provider.FinishLength:
		return message.StopLength
	case provider.FinishError, provider.FinishContentFilter:
		return message.StopError
	default:
		return message.StopEndTurn
	}
}

// NormalizeUsage maps the goai unified Usage to wonderful's unified Usage.
func NormalizeUsage(u provider.Usage) wfcore.Usage {
	return wfcore.Usage{
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		TotalTokens:      u.TotalTokens,
		ReasoningTokens:  u.ReasoningTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
	}
}

func mapUsage(u provider.Usage) *wfcore.Usage {
	if u.TotalTokens == 0 && u.InputTokens == 0 && u.OutputTokens == 0 {
		return nil
	}
	return &wfcore.Usage{
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		TotalTokens:      u.TotalTokens,
		ReasoningTokens:  u.ReasoningTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
	}
}

func errProvider(code wfcore.WFCode, msg string) *wfcore.WFError {
	return &wfcore.WFError{Code: code, Op: "provider", Msg: msg, Hint: "check wire format, model, and credentials"}
}

func mapProviderError(err error) *wfcore.WFError {
	if err == nil {
		return nil
	}
	var api *goai.APIError
	if errors.As(err, &api) {
		lower := strings.ToLower(api.Message)
		switch {
		case api.StatusCode == 429 && (strings.Contains(lower, "quota") || strings.Contains(lower, "billing") || strings.Contains(lower, "free_campaign_global_limit")):
			return &wfcore.WFError{Code: wfcore.WF2001, Op: "provider_quota_fail_fast", Msg: api.Message, Hint: "quota/billing: do not retry"}
		case api.StatusCode >= 500 || api.IsRetryable:
			return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: api.Message, Hint: "retries exhausted"}
		case api.StatusCode == 400 && (strings.Contains(lower, "invalid") || strings.Contains(lower, "json")):
			return &wfcore.WFError{Code: wfcore.WF2003, Op: "provider_argument_rejected", Msg: api.Message, Hint: "repair or reject tool arguments"}
		default:
			return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: api.Message, Hint: "retries exhausted"}
		}
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "retired"):
		return &wfcore.WFError{Code: wfcore.WF2005, Op: "provider_retired_model", Msg: err.Error(), Hint: "choose a non-retired model"}
	case strings.Contains(lower, "quota") || strings.Contains(lower, "billing"):
		return &wfcore.WFError{Code: wfcore.WF2001, Op: "provider_quota_fail_fast", Msg: err.Error(), Hint: "quota/billing: do not retry"}
	case strings.Contains(lower, "timeout"), strings.Contains(lower, "connection"), strings.Contains(lower, "unreachable"):
		return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: err.Error(), Hint: "retries exhausted"}
	default:
		return &wfcore.WFError{Code: wfcore.WF2002, Op: "provider_retry_exhausted", Msg: err.Error(), Hint: "retries exhausted"}
	}
}
