package wfcore

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// EventSchema is the stable headless event schema id.
const EventSchema = "wf.event.v1"

// --- three event domains ------------------------------------------------------

// SessionEvent is a durable fact (written to the session log).
type SessionEvent interface{ sessionEvent() }

type UserTurnAdded struct {
	ID  message.MessageID
	Gen message.Generation
}
type ToolCallRecorded struct {
	ID  message.ToolCallID
	Gen message.Generation
}
type ToolResultRecorded struct {
	ID      message.ToolCallID
	Gen     message.Generation
	IsError bool
}
type CompactionApplied struct {
	Summary   string
	FirstKept int
}
type Rewind struct{ To message.Generation }
type SessionTurnFinished struct {
	Gen    message.Generation
	Reason ExitReason
}

func (UserTurnAdded) sessionEvent()       {}
func (ToolCallRecorded) sessionEvent()    {}
func (ToolResultRecorded) sessionEvent()  {}
func (CompactionApplied) sessionEvent()   {}
func (Rewind) sessionEvent()              {}
func (SessionTurnFinished) sessionEvent() {}

// AgentEvent is a live event consumed by frontends; it is never written to the log.
type AgentEvent interface{ agentEvent() }

type StepStarted struct{ Gen message.Generation }
type AgentTurnStarted struct{ Gen message.Generation }
type TextDelta struct {
	Gen  message.Generation
	Text string
}
type ToolStarted struct {
	Gen  message.Generation
	ID   message.ToolCallID
	Name string
}
type ToolFinished struct {
	Gen  message.Generation
	ID   message.ToolCallID
	Name string
	OK   bool
}

// ToolProgressed is one mid-call frame from a long-running tool. Kind is
// producer-defined ("log_chunk", "chunk", ...) and Payload is opaque.
type ToolProgressed struct {
	Gen     message.Generation
	ID      message.ToolCallID
	Kind    string
	Payload any
}
type AgentTurnFinished struct {
	Gen    message.Generation
	Reason ExitReason
}
type ErrorEvent struct{ Code WFCode }
type QuestionAsked struct {
	CallID string
	Count  int
}
type QuestionAnswered struct {
	CallID  string
	Outcome string
}

// ContextUsageWarn is one context waterline crossing (issue 0201). It is a live
// event; the durable account lives in the usage ledger.
type ContextUsageWarn struct {
	Percent int
	Tokens  uint64
	Window  uint64
}

func (StepStarted) agentEvent()       {}
func (AgentTurnStarted) agentEvent()  {}
func (TextDelta) agentEvent()         {}
func (ToolStarted) agentEvent()       {}
func (ToolFinished) agentEvent()      {}
func (ToolProgressed) agentEvent()    {}
func (AgentTurnFinished) agentEvent() {}
func (ErrorEvent) agentEvent()        {}
func (QuestionAsked) agentEvent()     {}
func (QuestionAnswered) agentEvent()  {}
func (ContextUsageWarn) agentEvent()  {}

// CapabilityEvent is a policy/adapter seam event; it must not import the engine.
type CapabilityEvent interface{ capabilityEvent() }

type FsRead struct{ Path string }
type ToolsPre struct{ Name string }
type TelemetrySpan struct{ Name string }

// CredentialResolved is the only credential fact that may leave a store: the
// non-secret reference and whether a value was found (0505 AC-02). No value,
// length or digest may be added to this struct.
type CredentialResolved struct {
	Ref     CredentialRef
	Present bool
}

// ConfigSource reports one applied configuration source (0602). Label is a
// synthetic name for managed/remote sources, never a secret or a raw path.
type ConfigSource struct {
	Kind  string
	Label string
	Risk  string
}

// HookFired reports one hook that returned a decision (0601). It carries no
// command output.
type HookFired struct {
	Event    string
	Hook     string
	Decision string
}

// HookFailed reports a hook that failed open (spawn, timeout, bad JSON, or a
// non-2 non-zero exit).
type HookFailed struct {
	Event  string
	Hook   string
	Reason string
}

func (FsRead) capabilityEvent()             {}
func (ToolsPre) capabilityEvent()           {}
func (TelemetrySpan) capabilityEvent()      {}
func (CredentialResolved) capabilityEvent() {}
func (ConfigSource) capabilityEvent()       {}
func (HookFired) capabilityEvent()          {}
func (HookFailed) capabilityEvent()         {}

// PluginUntrusted reports an externally configured plugin (an MCP server) that
// declares external reach but is not listed in [plugins] trusted. Under
// policy.plugin_trust = "warn" it is advisory; "enforce" turns it into WF1013.
type PluginUntrusted struct {
	Plugin      string   `json:"plugin"`
	Permissions []string `json:"permissions"`
	HowToTrust  string   `json:"how_to_trust"`
}

func (PluginUntrusted) capabilityEvent() {}

// McpServerReady reports a server that connected and injected its tools.
type McpServerReady struct {
	Server   string
	Protocol string
	Tools    int
}

// McpServerFailed reports a server that could not be joined into the pool.
type McpServerFailed struct {
	Server string
	Reason string
}

func (McpServerReady) capabilityEvent()  {}
func (McpServerFailed) capabilityEvent() {}

// ApprovalRequested reports that an action is waiting for a human answer. It
// carries no secret, only the non-secret target and a ticket.
type ApprovalRequested struct {
	Ticket     uint64
	Kind       string
	Target     string
	ToolCallID string
}

// ApprovalResolved reports the verdict that landed, exactly once per decision.
// Ticket is 0 when the decision did not come from a human.
type ApprovalResolved struct {
	Ticket   uint64
	Decision string // allow | deny
	Answer   string // yes | no, empty for a policy decision
}

// ApprovalDenied reports a denied action and why, once, at the moment it lands.
type ApprovalDenied struct {
	Kind       string
	Target     string
	ToolCallID string
	Reason     string
}

// SandboxApplied reports the confinement that was applied to a command.
type SandboxApplied struct {
	Backend string
	Profile string
	Roots   []string
}

// SandboxDenied reports why a command was not allowed to run. It carries no
// secret, only a backend, profile and reason.
type SandboxDenied struct {
	Backend string
	Profile string
	Reason  string
}

func (SandboxApplied) capabilityEvent() {}
func (SandboxDenied) capabilityEvent()  {}

func (ApprovalRequested) capabilityEvent() {}
func (ApprovalResolved) capabilityEvent()  {}
func (ApprovalDenied) capabilityEvent()    {}

// --- envelopes and bus -------------------------------------------------------

// Envelope is one bus message.
type Envelope interface{ envelope() }

type SessionEnvelope struct{ Event SessionEvent }
type AgentEnvelope struct{ Event AgentEvent }
type CapabilityEnvelope struct{ Event CapabilityEvent }

func (SessionEnvelope) envelope()    {}
func (AgentEnvelope) envelope()      {}
func (CapabilityEnvelope) envelope() {}

// EventSink is a passive subscriber. Implementations must not mutate engine state.
type EventSink interface {
	OnAgent(ctx context.Context, ev AgentEvent) error
}

// EventSinkSetter is implemented by services that publish agent events. The
// sink belongs to one invocation, so the runner attaches it after the graph is
// instantiated and before the first turn.
type EventSinkSetter interface {
	SetAgentSink(EventSink)
}

// EventBus is a bounded, non-blocking fan-out. A full buffer increments Lagged
// instead of blocking the engine; the frontend can request session replay.
type EventBus struct {
	ch         chan Envelope
	lagged     atomic.Uint64
	dropped    atomic.Uint64
	generation atomic.Uint64
}

// NewEventBus creates a bus with the given capacity (minimum 1).
func NewEventBus(capacity int) *EventBus {
	if capacity < 1 {
		capacity = 1
	}
	return &EventBus{ch: make(chan Envelope, capacity)}
}

// Events is the consumer side.
func (b *EventBus) Events() <-chan Envelope { return b.ch }

// Lagged reports how many publishes were dropped because the buffer was full.
func (b *EventBus) Lagged() uint64 { return b.lagged.Load() }

// DroppedStale reports stale-generation deltas rejected by the generation gate.
func (b *EventBus) DroppedStale() uint64 { return b.dropped.Load() }

// SetGeneration advances the current generation gate.
func (b *EventBus) SetGeneration(g message.Generation) {
	b.generation.Store(uint64(g))
}

func (b *EventBus) publish(env Envelope) bool {
	select {
	case b.ch <- env:
		return true
	default:
		b.lagged.Add(1)
		return false
	}
}

// PublishAgent publishes a live event, dropping stale TextDelta generations.
func (b *EventBus) PublishAgent(ev AgentEvent) bool {
	if d, ok := ev.(TextDelta); ok && uint64(d.Gen) < b.generation.Load() {
		b.dropped.Add(1)
		return false
	}
	return b.publish(AgentEnvelope{Event: ev})
}

// PublishSession publishes a durable event envelope (0105 consumes this).
func (b *EventBus) PublishSession(ev SessionEvent) bool {
	return b.publish(SessionEnvelope{Event: ev})
}

// PublishCapability publishes a seam event.
func (b *EventBus) PublishCapability(ev CapabilityEvent) bool {
	return b.publish(CapabilityEnvelope{Event: ev})
}

// Close closes the consumer channel.
func (b *EventBus) Close() { close(b.ch) }

// IsStaleDelta reports whether delta belongs to an older generation.
func IsStaleDelta(current, delta message.Generation) bool { return delta < current }

// CheckEventSchema validates a schema id against wf.event.v1.
func CheckEventSchema(id string) error {
	if id != EventSchema {
		return &WFError{Code: WF4101, Op: "event_schema_mismatch",
			Msg: "unsupported event schema " + id, Hint: "expected " + EventSchema}
	}
	return nil
}

// BusSink adapts a bus to EventSink.
type BusSink struct{ Bus *EventBus }

func (s BusSink) OnAgent(_ context.Context, ev AgentEvent) error {
	if s.Bus != nil && !s.Bus.PublishAgent(ev) {
		// lag is explicit; not an engine error
		return nil
	}
	return nil
}

// --- stable wire format ------------------------------------------------------

type wireAgentEvent struct {
	Schema     string `json:"schema"`
	Type       string `json:"type"`
	Generation uint64 `json:"generation,omitempty"`
	Text       string `json:"text,omitempty"`
	ToolID     string `json:"tool_id,omitempty"`
	Name       string `json:"name,omitempty"`
	CallID     string `json:"call_id,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	OK         *bool  `json:"ok,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Code       string `json:"code,omitempty"`
	Percent    int    `json:"percent,omitempty"`
	Tokens     uint64 `json:"tokens,omitempty"`
	Window     uint64 `json:"window,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Payload    any    `json:"payload,omitempty"`
}

// MarshalAgentEvent serialises a live event to the stable wf.event.v1 bytes.
func MarshalAgentEvent(ev AgentEvent) ([]byte, error) {
	w := wireAgentEvent{Schema: EventSchema}
	switch v := ev.(type) {
	case StepStarted:
		w.Type, w.Generation = "step_started", uint64(v.Gen)
	case AgentTurnStarted:
		w.Type, w.Generation = "turn_started", uint64(v.Gen)
	case TextDelta:
		w.Type, w.Generation, w.Text = "text_delta", uint64(v.Gen), v.Text
	case ToolStarted:
		w.Type, w.Generation, w.ToolID, w.Name = "tool_started", uint64(v.Gen), string(v.ID), v.Name
	case ToolFinished:
		ok := v.OK
		w.Type, w.Generation, w.ToolID, w.Name, w.OK = "tool_finished", uint64(v.Gen), string(v.ID), v.Name, &ok
	case ToolProgressed:
		w.Type, w.Generation, w.ToolID, w.Kind, w.Payload = "tool_progress", uint64(v.Gen), string(v.ID), v.Kind, v.Payload
	case AgentTurnFinished:
		w.Type, w.Generation, w.Reason = "turn_finished", uint64(v.Gen), string(v.Reason.Kind)
	case ErrorEvent:
		w.Type, w.Code = "error", string(v.Code)
	case QuestionAsked:
		w.Type, w.CallID = "question_asked", v.CallID
	case QuestionAnswered:
		w.Type, w.CallID, w.Outcome = "question_answered", v.CallID, v.Outcome
	case ContextUsageWarn:
		w.Type, w.Percent, w.Tokens, w.Window = "context_usage_warn", v.Percent, v.Tokens, v.Window
	default:
		w.Type = "unknown"
	}
	return json.Marshal(w)
}
