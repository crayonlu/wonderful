// Package wfengine implements the default TurnEngine (issue 0102).
package wfengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// ctx is retained so provider/registry can be resolved after the whole
	// graph has initialised; optional dependencies are not ordered edges.
	ctx *wfcore.PluginCtx

	mu   sync.Mutex
	runs map[wfcore.ChainID]*runState
}

type runState struct {
	mu          sync.Mutex
	running     bool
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
	e.ctx = cx
	e.resolve()
	wfcore.Provide[wfcore.TurnEngine](cx, e)
	return nil
}

// resolve binds services that are published later than this plugin. The graph
// orders optional dependencies after their dependents, so a provider or tool
// registry may not exist yet at Init time.
func (e *Engine) resolve() {
	if e.ctx == nil {
		return
	}
	if e.provider == nil {
		if p, ok := wfcore.Get[wfcore.Provider](e.ctx); ok {
			e.provider = p
		}
	}
	if e.registry == nil {
		if r, ok := wfcore.Get[wfcore.ToolRegistry](e.ctx); ok {
			e.registry = r
		}
	}
}

// SetAgentSink attaches the agent-event sink (stream-json / UI consumers). It is
// set by the headless runner after the graph is instantiated, because the sink
// belongs to the invocation, not to the plugin.
func (e *Engine) SetAgentSink(s wfcore.EventSink) { e.agentSink = s }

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

// emitAgent forwards one agent event to the sink without an engine Event.
func (e *Engine) emitAgent(ev wfcore.AgentEvent) {
	if e.agentSink == nil || ev == nil {
		return
	}
	_ = e.agentSink.OnAgent(context.Background(), ev)
}

// RunTurn executes the outer follow-up loop and inner steering loop.
// truncatedToolBatch reports whether the model ran out of output budget while
// emitting tool calls. Such arguments are structurally incomplete: executing
// them would apply a half-written file or a cut-off command, so they are failed
// instead (WF3006) and the model is asked to retry in smaller pieces.
func truncatedToolBatch(asst message.ItemAssistant, calls []message.ItemToolCall) bool {
	return asst.Stop == message.StopLength && len(calls) > 0
}

// truncatedResults fails every call of a truncated batch without touching a
// tool, while still emitting ToolStarted so stream consumers see the tool
// lifecycle; ToolFinished is emitted by the caller after results are logged.
func (e *Engine) truncatedResults(cx *wfcore.TurnCtx, gen message.Generation, calls []message.ItemToolCall) []message.Message {
	const text = "WF3006: the tool call was cut off by the output token limit before its arguments were complete, so nothing was executed. Re-issue it with a smaller payload (split a large write into several calls)."
	out := make([]message.Message, len(calls))
	for i, c := range calls {
		e.emitAgent(wfcore.ToolStarted{Gen: gen, ID: c.ID, Name: c.Name})
		if cx != nil && cx.Live != nil {
			cx.Live.ToolStarted(gen, c)
		}
		out[i] = message.ItemToolResult{
			ID: c.ID, Content: []message.Content{{Type: "text", Text: text}}, IsError: true, Gen: gen,
		}
	}
	return out
}

// emitToolsFinished notifies stream consumers and the live observer after tool
// results have been normalized (fillEmptyToolResults) and durably committed to
// cx.Log, so listeners reading the session log see the persisted results.
func (e *Engine) emitToolsFinished(cx *wfcore.TurnCtx, gen message.Generation, calls []message.ItemToolCall, results []message.Message) {
	for i, c := range calls {
		isErr := true
		if i < len(results) {
			if tr, ok := results[i].(message.ItemToolResult); ok {
				isErr = tr.IsError
			}
		}
		e.emitAgent(wfcore.ToolFinished{Gen: gen, ID: c.ID, Name: c.Name, OK: !isErr})
		if cx != nil && cx.Live != nil {
			cx.Live.ToolFinished(gen, c, isErr)
		}
	}
}

func (e *Engine) runTools(ctx context.Context, cx *wfcore.TurnCtx, gen message.Generation, calls []message.ItemToolCall) ([]message.Message, []message.Message, bool, wfcore.ExitKind) {
	// Mid-call progress reaches stream consumers but never the model context:
	// only the final result does.
	progress := func(g message.Generation, p wfcore.ToolProgress) {
		e.emitAgent(wfcore.ToolProgressed{Gen: g, ID: p.CallID, Kind: p.Kind, Payload: p.Payload})
	}
	starts := make(map[message.ToolCallID]time.Time, len(calls))
	for _, c := range calls {
		starts[c.ID] = time.Now()
		// Stream consumers need the tool lifecycle too, not only wf.live.
		e.emitAgent(wfcore.ToolStarted{Gen: gen, ID: c.ID, Name: c.Name})
		if cx != nil && cx.Live != nil {
			cx.Live.ToolStarted(gen, c)
		}
	}
	recordToolTelemetry := func(out []message.Message) {
		if cx == nil || cx.Telemetry == nil {
			return
		}
		turn := wfcore.TurnID(cx.Chain, gen)
		for i, c := range calls {
			isErr := true
			if i < len(out) {
				if tr, ok := out[i].(message.ItemToolResult); ok {
					isErr = tr.IsError
				}
			}
			cx.Telemetry.Tool(cx.SessionID, turn, c.Name, time.Since(starts[c.ID]), !isErr)
		}
	}
	if e.registry != nil {
		tcalls := make([]wfcore.ToolCall, len(calls))
		for i, c := range calls {
			tcalls[i] = wfcore.ToolCall{ID: c.ID, Name: c.Name, Args: c.Arguments, Index: i}
		}
		var trs []wfcore.ToolResult
		var err error
		if pr, ok := e.registry.(wfcore.ProgressRegistry); ok {
			trs, err = pr.ExecuteBatchWithProgress(ctx, tcalls, gen, progress)
		} else {
			trs, err = e.registry.ExecuteBatch(ctx, tcalls)
		}
		out := make([]message.Message, len(calls))
		stop := wfcore.ExitKind("")
		var followUps []message.Message
		for i, c := range calls {
			if err == nil && i < len(trs) {
				out[i] = message.ItemToolResult{ID: c.ID, Content: []message.Content{{Type: "text", Text: trs[i].Content}}, IsError: trs[i].IsError, Gen: gen}
				if stop == "" && trs[i].StopTurn != "" {
					stop = trs[i].StopTurn
				}
				followUps = append(followUps, trs[i].FollowUps...)
			} else {
				out[i] = message.ErrorToolResult(c.ID, gen, registryFailureText(err))
			}
		}
		recordToolTelemetry(out)
		return out, followUps, ctx.Err() != nil, stop
	}
	results := make([]message.ItemToolResult, len(calls))
	stops := make([]wfcore.ExitKind, len(calls))
	follows := make([][]message.Message, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		i, call := i, call
		wg.Add(1)
		go func() {
			defer wg.Done()
			tool := e.tools[call.Name]
			if tool == nil {
				results[i] = message.ErrorToolResult(call.ID, gen, "unknown tool "+call.Name+"; call a registered tool by its exact name")
				return
			}
			tctx, cancel := context.WithTimeout(ctx, e.cfg.ToolTimeout)
			defer cancel()
			res, err := tool.Invoke(wfcore.WithToolProgress(tctx, call.ID, gen, progress), call.Arguments)
			if err != nil {
				results[i] = message.ErrorToolResult(call.ID, gen, err.Error())
				return
			}
			results[i] = message.ItemToolResult{ID: call.ID, Content: []message.Content{{Type: "text", Text: res.Content}}, IsError: res.IsError, Gen: gen}
			stops[i] = res.StopTurn
			follows[i] = res.FollowUps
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
	recordToolTelemetry(out)
	stop := wfcore.ExitKind("")
	for _, k := range stops {
		if k != "" {
			stop = k
			break
		}
	}
	var followUps []message.Message
	for _, f := range follows {
		followUps = append(followUps, f...)
	}
	return out, followUps, interrupted, stop
}

func (e *Engine) guard(r *runState, calls []message.ItemToolCall, results []message.Message, gen message.Generation) (*wfcore.ExitReason, message.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var reminder message.Message
	for i, it := range results {
		tr, ok := it.(message.ItemToolResult)
		if !ok || !tr.IsError {
			continue
		}
		key := signature(calls[i], tr)
		r.guard[key]++
		if r.guard[key] == e.cfg.LoopGuardThreshold {
			text := "A tool keeps failing with the same error. Change approach."
			if i < len(calls) {
				text = guardReminderText(calls[i], tr, r.guard[key])
			}
			reminder = message.ItemUser{ID: "guard", Gen: gen, SyntheticReason: message.SyntheticSystemReminder, Content: []message.Content{{Type: "text", Text: text}}}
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
