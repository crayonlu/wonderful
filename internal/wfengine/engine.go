// Package wfengine implements the default TurnEngine (issue 0102).
package wfengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// EventType is the minimal engine event surface used by tests/0104.
type EventType string

const (
	EventTurnStarted  EventType = "turn_started"
	EventStepStarted  EventType = "step_started"
	EventTurnFinished EventType = "turn_finished"
	EventGuardWarning EventType = "guard_warning"
)

// Event is one engine lifecycle event.
type Event struct {
	Type       EventType
	Chain      wfcore.ChainID
	Generation message.Generation
	Step       int
	Reason     wfcore.ExitReason
	Messages   []message.Message
}

// EventSink receives engine events (0104 will adapt this to the typed bus).
type EventSink interface{ Emit(Event) }

// State is the explicit per-run state (0102 §3).
type State string

const (
	StateIdle        State = "idle"
	StateTurnStart   State = "turn_start"
	StateRequest     State = "request"
	StateToolBatch   State = "tool_batch"
	StateTurnEnd     State = "turn_end"
	StateFollowUp    State = "follow_up"
	StateInterrupted State = "interrupted"
	StatePaused      State = "paused"
)

type noopSink struct{}

func (noopSink) Emit(Event) {}

// QueueMode controls how many queued control items are injected at once.
type QueueMode string

const (
	ModeAll        QueueMode = "all"
	ModeOneAtATime QueueMode = "one-at-a-time"
)

// Config is the engine.default configuration.
type Config struct {
	LoopGuardWindow    int
	LoopGuardThreshold int
	SteerMode          QueueMode
	FollowUpMode       QueueMode
	ToolTimeout        time.Duration
}

func (c Config) withDefaults() Config {
	if c.LoopGuardWindow <= 0 {
		c.LoopGuardWindow = 8
	}
	if c.LoopGuardThreshold <= 0 {
		c.LoopGuardThreshold = 3
	}
	if c.SteerMode == "" {
		c.SteerMode = ModeOneAtATime
	}
	if c.FollowUpMode == "" {
		c.FollowUpMode = ModeAll
	}
	if c.ToolTimeout <= 0 {
		c.ToolTimeout = 2 * time.Minute
	}
	return c
}

// Options wires the engine for tests or the plugin graph.
type Options struct {
	Provider  wfcore.Provider
	Tools     map[string]wfcore.Tool
	Registry  wfcore.ToolRegistry
	Events    EventSink
	AgentSink wfcore.EventSink
	Config    Config
}

// Engine is the default TurnEngine.
type Engine struct {
	provider  wfcore.Provider
	tools     map[string]wfcore.Tool
	registry  wfcore.ToolRegistry
	events    EventSink
	agentSink wfcore.EventSink
	cfg       Config

	mu   sync.Mutex
	runs map[wfcore.ChainID]*runState
}

type runState struct {
	mu          sync.Mutex
	state       State
	steer       []message.Message
	follow      []message.Message
	interrupted bool
	cause       wfcore.Cause
	cancel      context.CancelFunc
	guard       map[string]int
}

// New builds an Engine; the plugin registry uses New(Options{}).
func New(opts Options) *Engine {
	if opts.Events == nil {
		opts.Events = noopSink{}
	}
	if opts.Tools == nil {
		opts.Tools = map[string]wfcore.Tool{}
	}
	return &Engine{
		provider:  opts.Provider,
		tools:     opts.Tools,
		registry:  opts.Registry,
		events:    opts.Events,
		agentSink: opts.AgentSink,
		cfg:       opts.Config.withDefaults(),
		runs:      map[wfcore.ChainID]*runState{},
	}
}

func (e *Engine) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: "engine.default", Version: "0.0.0", Kind: wfcore.KindTurnEngine,
		RequiresOptional: []wfcore.PluginID{"provider.goai"},
		ABI:              wfcore.PluginABI,
	}
}

// Init takes an injected Provider if the graph has one; options remain for tests.
func (e *Engine) Init(cx *wfcore.PluginCtx) error {
	if e.provider == nil {
		if p, ok := wfcore.Get[wfcore.Provider](cx); ok {
			e.provider = p
		}
	}
	if e.registry == nil {
		if r, ok := wfcore.Get[wfcore.ToolRegistry](cx); ok {
			e.registry = r
		}
	}
	return nil
}

func (e *Engine) Shutdown() {}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return New(Options{}).Meta() },
		New:  func() wfcore.Plugin { return New(Options{}) },
	})
}

func (e *Engine) runFor(chain wfcore.ChainID) *runState {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.runs[chain]
	if r == nil {
		r = &runState{state: StateIdle, guard: map[string]int{}}
		e.runs[chain] = r
	}
	return r
}

func (e *Engine) lookupRun(chain wfcore.ChainID) *runState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runs[chain]
}

func (e *Engine) emit(ev Event) {
	e.events.Emit(ev)
	if e.agentSink == nil {
		return
	}
	var ae wfcore.AgentEvent
	switch ev.Type {
	case EventTurnStarted:
		ae = wfcore.AgentTurnStarted{Gen: ev.Generation}
	case EventStepStarted:
		ae = wfcore.StepStarted{Gen: ev.Generation}
	case EventTurnFinished:
		ae = wfcore.AgentTurnFinished{Gen: ev.Generation, Reason: ev.Reason}
	case EventGuardWarning:
		ae = wfcore.ErrorEvent{Code: ev.Reason.Code}
	}
	if ae != nil {
		_ = e.agentSink.OnAgent(context.Background(), ae)
	}
}

// RunTurn executes the outer follow-up loop and inner steering loop.
func (e *Engine) RunTurn(ctx context.Context, cx *wfcore.TurnCtx) (*wfcore.TurnOutcome, error) {
	if cx == nil {
		return nil, fmt.Errorf("engine: nil TurnCtx")
	}
	if e.provider == nil {
		return nil, fmt.Errorf("engine: no Provider configured")
	}
	chain := cx.Chain
	if chain == "" {
		chain = "default"
	}
	r := e.runFor(chain)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()

	msgs := cloneMessages(cx.Messages)
	gen := message.Generation(1)
	if cx.Log != nil {
		if err := cx.Log.Recover(); err != nil {
			return nil, err
		}
		derived, err := cx.Log.Messages()
		if err != nil {
			return nil, err
		}
		msgs = derived
		if g := cx.Log.NextGeneration(); g > 0 {
			gen = g
		}
	}
	endRecorded := false
	recordEnd := func(reason wfcore.ExitReason) {
		if cx.Log == nil || endRecorded {
			return
		}
		_ = cx.Log.RecordTurnEnd(gen, reason)
		endRecorded = true
	}
	maxTurns := cx.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 100
	}

	for turnNo := 0; turnNo < maxTurns; turnNo++ {
		endRecorded = false
		r.transition(StateTurnStart)
		e.emit(Event{Type: EventTurnStarted, Chain: chain, Generation: gen})
		step := 0
		follow := false
		for {
			step++
			r.transition(StateRequest)
			e.emit(Event{Type: EventStepStarted, Chain: chain, Generation: gen, Step: step})
			assistant, calls, err := e.request(runCtx, cx, msgs, gen)
			if err != nil {
				if r.wasInterrupted() {
					e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
						Reason: wfcore.ExitReason{Kind: wfcore.ExitInterrupted}, Messages: msgs})
					recordEnd(wfcore.ExitReason{Kind: wfcore.ExitInterrupted})
					return exit(chain, gen, wfcore.ExitInterrupted), nil
				}
				return nil, err
			}
			if cx.Log != nil {
				if err := cx.Log.RecordAssistant(gen, assistant, calls); err != nil {
					return nil, err
				}
			}
			msgs = append(msgs, assistant)
			for _, c := range calls {
				msgs = append(msgs, c)
			}
			if len(calls) == 0 {
				r.transition(StateTurnEnd)
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
					Reason: wfcore.ExitReason{Kind: wfcore.ExitStop}, Messages: msgs})
				recordEnd(wfcore.ExitReason{Kind: wfcore.ExitStop})
				if fups := r.takeFollowUp(e.cfg.FollowUpMode); len(fups) > 0 {
					r.transition(StateFollowUp)
					msgs = append(msgs, setGeneration(fups, gen)...)
					gen++
					follow = true
					break
				}
				r.transition(StateIdle)
				return exit(chain, gen, wfcore.ExitStop), nil
			}

			r.transition(StateToolBatch)
			results, interrupted := e.runTools(runCtx, gen, calls)
			r.transition(StateTurnEnd)
			if cx.Log != nil {
				trs := make([]message.ItemToolResult, 0, len(results))
				for _, m := range results {
					if tr, ok := m.(message.ItemToolResult); ok {
						trs = append(trs, tr)
					}
				}
				if err := cx.Log.RecordToolResults(gen, trs); err != nil {
					return nil, err
				}
			}
			msgs = append(msgs, results...)
			if interrupted {
				r.transition(StateInterrupted)
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step,
					Reason: wfcore.ExitReason{Kind: wfcore.ExitInterrupted}, Messages: msgs})
				recordEnd(wfcore.ExitReason{Kind: wfcore.ExitInterrupted})
				return exit(chain, gen, wfcore.ExitInterrupted), nil
			}
			if reason, reminder := e.guard(r, calls, results, gen); reason != nil {
				r.transition(StatePaused)
				e.emit(Event{Type: EventGuardWarning, Chain: chain, Generation: gen, Step: step, Reason: *reason, Messages: msgs})
				e.emit(Event{Type: EventTurnFinished, Chain: chain, Generation: gen, Step: step, Reason: *reason, Messages: msgs})
				recordEnd(*reason)
				return exit(chain, gen, reason.Kind), nil
			} else if reminder != nil {
				msgs = append(msgs, reminder)
				e.emit(Event{Type: EventGuardWarning, Chain: chain, Generation: gen, Step: step, Reason: wfcore.ExitReason{Kind: wfcore.ExitError, Code: wfcore.WF9001}})
			}

			// Steer is injected exactly after the tool batch and before the next request.
			if st := r.takeSteer(e.cfg.SteerMode); len(st) > 0 {
				msgs = append(msgs, setGeneration(st, gen)...)
			}
		}
		if !follow {
			break
		}
	}
	return exit(chain, gen, wfcore.ExitStop), nil
}

func exit(chain wfcore.ChainID, gen message.Generation, kind wfcore.ExitKind) *wfcore.TurnOutcome {
	return &wfcore.TurnOutcome{Chain: chain, Generation: gen, Reason: wfcore.ExitReason{Kind: kind}}
}

// request calls the Provider once and aggregates the assistant/tool stream.
func (e *Engine) request(ctx context.Context, cx *wfcore.TurnCtx, msgs []message.Message, gen message.Generation) (message.ItemAssistant, []message.ItemToolCall, error) {
	stream, err := e.provider.Stream(ctx, &wfcore.Request{
		Model: cx.Model, System: cx.System, Messages: msgs, MaxRetries: 0,
		ReasoningEffort: cx.Effort,
	})
	if err != nil {
		return message.ItemAssistant{}, nil, err
	}
	var text, reasoning string
	var calls []message.ItemToolCall
	var finish message.StopReason
	for {
		d, ok, err := stream.Next()
		if err != nil {
			return message.ItemAssistant{}, nil, err
		}
		if !ok {
			break
		}
		text += d.Text
		reasoning += d.Reasoning
		if d.ToolCall != nil {
			tc := *d.ToolCall
			tc.Gen = gen
			calls = append(calls, tc)
		}
		if d.FinishReason != "" {
			finish = d.FinishReason
		}
	}
	asst := message.ItemAssistant{Content: []message.AssistantBlock{}, Stop: finish, Gen: gen}
	if text != "" {
		asst.Content = append(asst.Content, message.AssistantBlock{Type: "text", Text: text})
	}
	if reasoning != "" {
		asst.Content = append(asst.Content, message.AssistantBlock{Type: "reasoning", Text: reasoning})
	}
	return asst, calls, nil
}

// runTools executes all calls concurrently but returns results in call order.
func (e *Engine) runTools(ctx context.Context, gen message.Generation, calls []message.ItemToolCall) ([]message.Message, bool) {
	if e.registry != nil {
		tcalls := make([]wfcore.ToolCall, len(calls))
		for i, c := range calls {
			tcalls[i] = wfcore.ToolCall{ID: c.ID, Name: c.Name, Args: c.Arguments, Index: i}
		}
		trs, err := e.registry.ExecuteBatch(ctx, tcalls)
		out := make([]message.Message, len(calls))
		for i, c := range calls {
			if err == nil && i < len(trs) {
				out[i] = message.ItemToolResult{ID: c.ID, Content: []message.Content{{Type: "text", Text: trs[i].Content}}, IsError: trs[i].IsError, Gen: gen}
			} else {
				out[i] = message.ErrorToolResult(c.ID, gen, "tool registry failure")
			}
		}
		return out, ctx.Err() != nil
	}
	results := make([]message.ItemToolResult, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		i, call := i, call
		wg.Add(1)
		go func() {
			defer wg.Done()
			tool := e.tools[call.Name]
			if tool == nil {
				results[i] = message.ErrorToolResult(call.ID, gen, "unknown tool "+call.Name)
				return
			}
			tctx, cancel := context.WithTimeout(ctx, e.cfg.ToolTimeout)
			defer cancel()
			res, err := tool.Invoke(tctx, call.Arguments)
			if err != nil {
				results[i] = message.ErrorToolResult(call.ID, gen, err.Error())
				return
			}
			results[i] = message.ItemToolResult{ID: call.ID, Content: []message.Content{{Type: "text", Text: res.Content}}, IsError: res.IsError, Gen: gen}
		}()
	}
	wg.Wait()
	interrupted := ctx.Err() != nil
	out := make([]message.Message, len(results))
	for i, r := range results {
		if r.ID == "" {
			r = message.ErrorToolResult(calls[i].ID, gen, "interrupted or missing result")
			r.IsError = true
		}
		out[i] = r
	}
	return out, interrupted
}

func (e *Engine) guard(r *runState, calls []message.ItemToolCall, results []message.Message, gen message.Generation) (*wfcore.ExitReason, *message.ItemUser) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var reminder *message.ItemUser
	for i, it := range results {
		tr, ok := it.(message.ItemToolResult)
		if !ok || !tr.IsError {
			continue
		}
		key := signature(calls[i], tr)
		r.guard[key]++
		if r.guard[key] == e.cfg.LoopGuardThreshold {
			reminder = &message.ItemUser{ID: "guard", Gen: gen, Content: []message.Content{{Type: "text", Text: "A tool keeps failing with the same error. Change approach."}}}
		}
		if r.guard[key] >= 2*e.cfg.LoopGuardThreshold {
			return &wfcore.ExitReason{Kind: wfcore.ExitPausedByGuard, Code: wfcore.WF9002}, nil
		}
	}
	return nil, reminder
}

func signature(call message.ItemToolCall, res message.ItemToolResult) string {
	h := sha256.New()
	h.Write([]byte(call.Name))
	h.Write([]byte{0})
	h.Write(call.Arguments)
	h.Write([]byte{0})
	for _, c := range res.Content {
		h.Write([]byte(c.Text))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cloneMessages(in []message.Message) []message.Message {
	return append([]message.Message{}, in...)
}

func setGeneration(items []message.Message, gen message.Generation) []message.Message {
	out := make([]message.Message, len(items))
	for i, it := range items {
		switch v := it.(type) {
		case message.ItemUser:
			v.Gen = gen
			out[i] = v
		case message.ItemAssistant:
			v.Gen = gen
			out[i] = v
		case message.ItemToolCall:
			v.Gen = gen
			out[i] = v
		case message.ItemToolResult:
			v.Gen = gen
			out[i] = v
		case message.ItemUnknown:
			v.Gen = gen
			out[i] = v
		default:
			out[i] = it
		}
	}
	return out
}

func (r *runState) transition(to State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = to
}

func (r *runState) wasInterrupted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.interrupted
}

func (r *runState) takeSteer(mode QueueMode) []message.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steer) == 0 {
		return nil
	}
	n := len(r.steer)
	if mode == ModeOneAtATime {
		n = 1
	}
	out := append([]message.Message{}, r.steer[:n]...)
	r.steer = r.steer[n:]
	return out
}

func (r *runState) takeFollowUp(mode QueueMode) []message.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.follow) == 0 {
		return nil
	}
	n := len(r.follow)
	if mode == ModeOneAtATime {
		n = 1
	}
	out := append([]message.Message{}, r.follow[:n]...)
	r.follow = r.follow[n:]
	return out
}

// Steer queues items for injection after the current tool batch.
func (e *Engine) Steer(_ context.Context, chain wfcore.ChainID, items []message.Message) error {
	r := e.lookupRun(chain)
	if r == nil {
		return &wfcore.WFError{Code: wfcore.WF9004, Op: "unknown_chain", Msg: "unknown chain " + string(chain)}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steer = append(r.steer, items...)
	return nil
}

// FollowUp queues items for after the current turn's final answer.
func (e *Engine) FollowUp(_ context.Context, chain wfcore.ChainID, items []message.Message) error {
	r := e.lookupRun(chain)
	if r == nil {
		return &wfcore.WFError{Code: wfcore.WF9004, Op: "unknown_chain", Msg: "unknown chain " + string(chain)}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.follow = append(r.follow, items...)
	return nil
}

// Interrupt cancels the in-flight provider/tool work and closes the run.
func (e *Engine) Interrupt(_ context.Context, chain wfcore.ChainID, cause wfcore.Cause) error {
	r := e.lookupRun(chain)
	if r == nil {
		return &wfcore.WFError{Code: wfcore.WF9004, Op: "unknown_chain", Msg: "unknown chain " + string(chain)}
	}
	r.mu.Lock()
	r.interrupted = true
	r.state = StateInterrupted
	r.cause = cause
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}
