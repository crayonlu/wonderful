// Package wfprovider implements the unified `provider.goai` plugin (issue 0103).
// It wraps github.com/zendev-sh/goai's provider.LanguageModel and exposes the
// single wfcore.Provider seam; no wire/SSE/retry/usage code is written here.
package wfprovider

import (
	"context"
	"encoding/json"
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
	// count is set for wires that expose a count_tokens endpoint. The key is
	// held in memory only and never logged.
	count *countEndpoint
}

type countEndpoint struct {
	baseURL string
	apiKey  string
}

var (
	modelMu       sync.RWMutex
	modelRegistry = map[string]goaiModel{}

	cacheMu  sync.RWMutex
	cacheOff = map[string]bool{}
)

// SetPromptCacheDisabled records that a model must not receive cache
// breakpoints (config `prompt_cache = "off"`).
func SetPromptCacheDisabled(id string, off bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if off {
		cacheOff[id] = true
		return
	}
	delete(cacheOff, id)
}

func modelCacheEnabled(id string) bool {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	return !cacheOff[id]
}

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
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cacheOff = map[string]bool{}
}

func lookupModel(id string) (goaiModel, bool) {
	modelMu.RLock()
	defer modelMu.RUnlock()
	gm, ok := modelRegistry[id]
	return gm, ok
}

// registerCountEndpoint attaches the exact-count endpoint to a registered model.
// Configure calls it for Anthropic-wire specs. Tests call it directly.
func registerCountEndpoint(id, baseURL, apiKey string) {
	modelMu.Lock()
	defer modelMu.Unlock()
	gm, ok := modelRegistry[id]
	if !ok {
		return
	}
	gm.count = &countEndpoint{baseURL: baseURL, apiKey: apiKey}
	modelRegistry[id] = gm
}

// goaiProvider is the one unified Provider plugin.
type goaiProvider struct{}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{
				ID: PluginID, Version: "0.0.0", Kind: wfcore.KindProvider,
				RequiresOptional: []wfcore.PluginID{"credentials.file"},
				Permissions:      wfcore.Permissions{NetHosts: []string{"*"}, Secrets: true},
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
		Permissions:      wfcore.Permissions{NetHosts: []string{"*"}, Secrets: true},
		ABI:              wfcore.PluginABI,
	}
}

func (p *goaiProvider) Init(cx *wfcore.PluginCtx) error {
	store, _ := wfcore.Get[wfcore.CredentialStore](cx)
	if err := InitFromEnv(cx.Context(), store); err != nil {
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
	// Anthropic caches the prefix up to each cache_control breakpoint. Without a
	// breakpoint on the conversation, every turn re-bills the whole history; the
	// system prompt alone is cached by goai. Two breakpoints cover the previous
	// turn and the current one (the API allows four per request).
	if wire == message.WireAnthropicMessages && modelCacheEnabled(req.Model) {
		applyCacheBreakpoints(wireMsgs)
	}
	opts := []goai.Option{
		goai.WithSystem(string(req.System)),
		goai.WithMessages(wireMsgs...),
		goai.WithProviderOptions(wireOptions(wire)),
		// goai retries every 429, including quota/billing, and never retries a
		// stream that dies mid-frame. Both decisions belong to the typed policy
		// below, so its own retry loop is disabled.
		goai.WithMaxRetries(0),
	}
	if req.MaxOutputTokens > 0 {
		opts = append(opts, goai.WithMaxOutputTokens(req.MaxOutputTokens))
	}
	if len(req.Tools) > 0 {
		tools := make([]goai.Tool, 0, len(req.Tools))
		for _, td := range req.Tools {
			schema := td.Schema
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			desc := td.Description
			if desc == "" {
				desc = toolDescription(td.Name, schema)
			}
			tools = append(tools, goai.Tool{
				Name: td.Name, Description: desc, InputSchema: schema,
			})
		}
		opts = append(opts, goai.WithTools(tools...), goai.WithToolChoice(goai.ToolChoiceAuto))
	}
	st := &goaiStream{ctx: ctx, lm: gm.lm, wire: wire, opts: opts, max: req.MaxRetries}
	if err := st.ensure(); err != nil {
		return nil, err
	}
	return st, nil
}

// applyCacheBreakpoints marks the end of the two most recent messages as a
// cacheable prefix. The directive rides on the last content part, which is where
// Anthropic expects it.
func applyCacheBreakpoints(msgs []provider.Message) {
	marked := 0
	for i := len(msgs) - 1; i >= 0 && marked < 2; i-- {
		n := len(msgs[i].Content)
		if n == 0 {
			continue
		}
		if msgs[i].Content[n-1].CacheControl != "" {
			continue
		}
		msgs[i].Content[n-1].CacheControl = "ephemeral"
		marked++
	}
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
	switch w {
	case message.WireOpenAIChatCompletions:
		// qiniu/conatus-free and other OpenAI-compatible vendors speak chat
		// completions rather than the Responses API. WireOpenAICompatible is an
		// alias of this value, so it is covered here.
		return map[string]any{"useResponsesAPI": false}
	case message.WireOpenAIResponses, message.WireAzureOpenAIResponses, message.WireOpenAICodexResponses:
		// Codex models are Responses-only; saying so explicitly keeps the wire
		// family meaningful instead of relying on a provider default.
		return map[string]any{"useResponsesAPI": true}
	}
	return nil
}

type goaiStream struct {
	ctx  context.Context
	lm   provider.LanguageModel
	opts []goai.Option
	max  int

	cur      *goai.TextStream
	ch       <-chan provider.StreamChunk
	cancel   context.CancelFunc
	wire     message.WireFormat
	attempts int
	emitted  bool
	finished bool
	done     bool
	// finish is the step's terminal reason. goai reports it on
	// ChunkStepFinish; the final ChunkFinish often carries no reason at all,
	// so a tool-call turn would otherwise be reported as end_turn.
	finish message.StopReason
}

func (s *goaiStream) closeAttempt() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.cur = nil
	s.ch = nil
}

// ensure opens the request, retrying transport-level failures.
func (s *goaiStream) ensure() error {
	for {
		if err := s.ctx.Err(); err != nil {
			return mapProviderError(err)
		}
		attemptCtx, attemptCancel := context.WithCancel(s.ctx)
		cur, err := goai.StreamText(attemptCtx, s.lm, s.opts...)
		if err == nil {
			s.cur = cur
			s.ch = cur.Stream()
			s.cancel = attemptCancel
			return nil
		}
		attemptCancel()
		if !s.retry(err) {
			if cerr := s.ctx.Err(); cerr != nil {
				return mapProviderError(cerr)
			}
			return mapProviderError(err)
		}
	}
}

// retry reports whether another attempt is allowed. A turn that already
// emitted text or a tool call is never re-requested: replaying it would
// duplicate output.
func (s *goaiStream) retry(err error) bool {
	if s.emitted || s.finished || s.attempts >= s.max || s.ctx.Err() != nil || !retryableError(err) {
		return false
	}
	s.attempts++
	if err := backoff(s.ctx, err, s.attempts); err != nil {
		return false
	}
	s.done = false
	s.finished = false
	s.finish = ""
	return true
}

// Next maps one goai chunk, reopening the request if the stream died before
// producing any output.
func (s *goaiStream) Next() (wfcore.Delta, bool, error) {
	for {
		if s.done {
			return wfcore.Delta{}, false, nil
		}
		if err := s.ctx.Err(); err != nil {
			s.closeAttempt()
			s.done = true
			return wfcore.Delta{}, false, mapProviderError(err)
		}
		if s.cur == nil {
			if err := s.ensure(); err != nil {
				return wfcore.Delta{}, false, err
			}
		}
		d, ok, err := s.nextChunk()
		if err == nil {
			if !ok {
				s.closeAttempt()
			}
			if d.Text != "" || d.ToolCall != nil || d.Reasoning != "" || d.FinishReason != "" {
				s.emitted = true
			}
			return d, ok, nil
		}
		s.closeAttempt()
		if !s.retry(err) {
			s.done = true
			if cerr := s.ctx.Err(); cerr != nil {
				return wfcore.Delta{}, false, mapProviderError(cerr)
			}
			return wfcore.Delta{}, false, mapProviderError(err)
		}
	}
}

func (s *goaiStream) nextChunk() (wfcore.Delta, bool, error) {
	for {
		if err := s.ctx.Err(); err != nil {
			return wfcore.Delta{}, false, err
		}
		var (
			ch provider.StreamChunk
			ok bool
		)
		select {
		case <-s.ctx.Done():
			return wfcore.Delta{}, false, s.ctx.Err()
		case ch, ok = <-s.ch:
		}
		if !ok {
			break
		}
		switch ch.Type {
		case provider.ChunkText:
			return wfcore.Delta{Text: ch.Text}, true, nil
		case provider.ChunkReasoning:
			return wfcore.Delta{Reasoning: ch.Text}, true, nil
		case provider.ChunkToolCall:
			name := strings.TrimSpace(ch.ToolName)
			if ch.ToolCallID == "" && name == "" {
				continue
			}
			d := wfcore.Delta{}
			if ch.ToolCallID != "" {
				d.ToolCall = &message.ItemToolCall{
					ID:        message.ToolCallID(ch.ToolCallID),
					Name:      name,
					Arguments: normalizeToolArgs(ch.ToolInput),
					Gen:       1,
				}
			}
			return d, true, nil
		case provider.ChunkStepFinish:
			if ch.FinishReason != "" {
				s.finish = mapStop(ch.FinishReason)
			}
			continue
		case provider.ChunkFinish:
			// goai drops unparseable SSE JSON frames silently and still emits
			// ChunkFinish at EOF. A stream that never reported finish_reason is
			// an incomplete/corrupt stream (WF2004), never a clean stop.
			if ch.FinishReason != "" {
				s.finish = mapStop(ch.FinishReason)
			}
			if s.finish == "" {
				return wfcore.Delta{}, false, &wfcore.WFError{Code: wfcore.WF2004, Op: "sse_incomplete",
					Msg: "provider stream ended without finish_reason (possible bad SSE frames or truncation)"}
			}
			s.finished = true
			d := wfcore.Delta{FinishReason: s.finish, Usage: mapUsageForWire(ch.Usage, s.wire)}
			return d, true, nil
		case provider.ChunkError:
			err := ch.Error
			if err == nil {
				err = &wfcore.WFError{Code: wfcore.WF2004, Op: "sse_error",
					Msg: "provider stream emitted empty error chunk"}
			}
			return wfcore.Delta{}, false, err
		default:
			// skip control chunks (tool-call deltas, step boundaries)
			continue
		}
	}
	s.done = true
	if err := s.cur.Err(); err != nil {
		return wfcore.Delta{}, false, err
	}
	// goai closes the chunk channel without an error when the caller's context
	// is cancelled, so an aborted stream would otherwise look like a clean end.
	if err := s.ctx.Err(); err != nil {
		return wfcore.Delta{}, false, err
	}
	if !s.finished {
		return wfcore.Delta{}, false, &wfcore.WFError{Code: wfcore.WF2004, Op: "sse_incomplete",
			Msg: "provider stream closed before finish chunk (possible truncation or connection drop)"}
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
	return NormalizeUsageForWire(u, "")
}

// NormalizeUsageForWire keeps the cross-wire invariant that InputTokens is the
// full prompt. Anthropic (and Bedrock Converse) report cached tokens outside
// input_tokens, so they must be added; OpenAI and Google already include them,
// so adding there would double count.
func NormalizeUsageForWire(u provider.Usage, wire message.WireFormat) wfcore.Usage {
	in := u.InputTokens
	cache := u.CacheReadTokens + u.CacheWriteTokens
	disjoint := wire == message.WireAnthropicMessages || wire == message.WireBedrockConverse
	if !disjoint && cache > 0 {
		// Wire family alone is not enough: OpenAI-compatible gateways such as
		// qiniu report prompt_tokens as the uncached part and bill cache on top,
		// so total = prompt + cache + output. Detect that arithmetic rather than
		// assuming every "openai" wire follows OpenAI's inclusive convention.
		if u.CacheReadTokens > u.InputTokens ||
			(u.TotalTokens > 0 && u.TotalTokens >= u.InputTokens+cache+u.OutputTokens) {
			disjoint = true
		}
	}
	if disjoint {
		in += cache
	}
	total := u.TotalTokens
	if total == 0 || total < in+u.OutputTokens {
		total = in + u.OutputTokens
	}
	return wfcore.Usage{
		InputTokens:      in,
		OutputTokens:     u.OutputTokens,
		TotalTokens:      total,
		ReasoningTokens:  u.ReasoningTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
	}
}

func mapUsageForWire(u provider.Usage, wire message.WireFormat) *wfcore.Usage {
	if u.TotalTokens == 0 && u.InputTokens == 0 && u.OutputTokens == 0 {
		return nil
	}
	v := NormalizeUsageForWire(u, wire)
	return &v
}

func errProvider(code wfcore.WFCode, msg string) *wfcore.WFError {
	return &wfcore.WFError{Code: code, Op: "provider", Msg: msg, Hint: "check wire format, model, and credentials"}
}
