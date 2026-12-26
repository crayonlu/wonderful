package wfcore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// The capability interfaces below are intentionally small sketches at this stage.
// They are the Go form of the plugin kinds in docs/002-architecture.md; their
// behaviour is specified by the individual capability issues. Issue 0001 fixes
// the names and the seam, not the full semantics.

// ChainID identifies one uninterrupted run (steer/follow-up keep it).
type ChainID string

// Cause is the reason passed to Interrupt.
type Cause struct {
	Kind string
	Msg  string
}

// ExitKind is the typed turn outcome.
type ExitKind string

const (
	ExitStop           ExitKind = "stop"
	ExitInterrupted    ExitKind = "interrupted"
	ExitPausedByGuard  ExitKind = "paused_by_guard"
	ExitError          ExitKind = "error"
	ExitMaxTurns       ExitKind = "max_turns"
	ExitBudgetExceeded ExitKind = "budget_exceeded"
	// ExitTruncated means the model hit its output token limit before finishing
	// its answer. It is distinct from stop so a half-written answer is never
	// reported as complete.
	ExitTruncated ExitKind = "truncated"
	// ExitPlanAwaitingApproval ends a headless run at the plan gate: the model
	// submitted a plan and no approval source is available. Exit code is 0.
	ExitPlanAwaitingApproval ExitKind = "plan_awaiting_approval"
)

// ExitReason is the typed reason a turn ended.
type ExitReason struct {
	Kind ExitKind
	Code WFCode
}

// TurnEngine drives a conversational turn with explicit control operations.
type TurnEngine interface {
	Plugin
	RunTurn(ctx context.Context, cx *TurnCtx) (*TurnOutcome, error)
	Steer(ctx context.Context, chain ChainID, items []message.Message) error
	FollowUp(ctx context.Context, chain ChainID, items []message.Message) error
	Interrupt(ctx context.Context, chain ChainID, cause Cause) error
}

// TurnCtx is the per-turn context passed to a TurnEngine.
type TurnCtx struct {
	SessionID string
	TurnID    string
	Chain     ChainID
	System    []byte
	Messages  []message.Message
	Model     string
	Effort    string
	MaxTurns  int
	// Retries is the provider retry budget for this turn (0 = no retries).
	Retries int
	// Log is the durable transcript. When set, the engine reads messages from
	// it and commits every assistant message, tool result and turn end before
	// it continues, so a crash can always resume from committed state.
	Log TurnLog
	// Live is the optional wf.live observer: run, generation partial, tool
	// slots. It is visible before it is durable (deferred commit).
	Live TurnLive
	// Compactor runs before every request. It returns nil when the context
	// fits, so the engine keeps the fast path.
	Compactor Compactor
	// Telemetry, when set, records metadata-only spans (tool, llm, turn).
	Telemetry TelemetrySink
	// Meter, when set, gates every request on budget and records authoritative
	// usage after it. It never receives estimates.
	Meter TokenMeter
	// Counter, when set, returns the provider's exact prompt token count for a
	// request (Anthropic count_tokens). The engine uses it before a request
	// only when the estimate is near the window, then primes the meter.
	Counter TokenCounter
	// OnRequest observes every provider request before it is sent; 0404 uses
	// it to record the last canonical request for redelivery.
	OnRequest func(*Request)
	// Model, when set, runs PreModelRequest before each provider call and
	// PostModelResponse after it (0601). A non-nil PreModelRequest error fails
	// the turn; only tool hooks can silently rewrite.
	ModelHook ModelHook
	// CompactHook, when set, gates compaction: PreCompact may refuse, and
	// PostCompact fires only when a compaction actually happened (0601).
	CompactHook CompactHook
	// TodoGate, when set, may nudge the model once more when it ends a turn
	// with plain text while todo items remain unfinished. The engine bounds
	// its use by MaxTurns; the gate bounds it per turn.
	TodoGate TodoGate
}

// ModelHook runs around each provider request (0601).
type ModelHook interface {
	PreModelRequest(ctx context.Context, req *Request) error
	PostModelResponse(ctx context.Context, req *Request)
}

// CompactHook gates compaction (0601).
type CompactHook interface {
	PreCompact(ctx context.Context) (allow bool, reason string)
	PostCompact(ctx context.Context)
}

// ToolHookSetter installs the pre/post tool hooks (0601).
type ToolHookSetter interface {
	SetPreTool(func(context.Context, ToolCall) (json.RawMessage, error))
	AddPostTool(func(context.Context, ToolCall, *ToolResult) *ToolResult)
}

// TurnLog is the engine-facing durable transcript seam.
type TurnLog interface {
	Recover() error
	NextGeneration() message.Generation
	Messages() ([]message.Message, error)
	RecordAssistant(gen message.Generation, assistant message.ItemAssistant, calls []message.ItemToolCall) error
	RecordToolResults(gen message.Generation, results []message.ItemToolResult) error
	RecordTurnEnd(gen message.Generation, reason ExitReason) error
	// RecordCompaction appends the compaction event; the projection applies it.
	RecordCompaction(gen message.Generation, ev CompactionEvent) error
}

// TodoGate decides whether a plain-text turn end should be nudged back into
// work because todo items are still open (issue 0205).
type TodoGate interface {
	Nudge() (string, bool)
}

// UserLogger is the optional TurnLog extension for injecting a harness user
// message (a todo-gate nudge) into durable storage. Persisting it is what keeps
// replay equal to what was sent after a resume.
type UserLogger interface {
	RecordUser(msg message.ItemUser) error
}

// FollowUpLogger is the optional TurnLog extension for tool follow-ups. The
// follow-ups are persisted in the same entry as the results so the replayed
// request is byte-identical to the one that was sent.
type FollowUpLogger interface {
	RecordToolResultsWithFollowUps(gen message.Generation, results []message.ItemToolResult, followUps []message.Message) error
}

// TurnLive is the engine's streaming-progress observer (wf.live + task records).
type TurnLive interface {
	RunStarted()
	GenerationStarted(gen message.Generation)
	AssistantDelta(gen message.Generation, text string)
	AssistantCommitted(gen message.Generation, text string)
	ToolStarted(gen message.Generation, call message.ItemToolCall)
	ToolFinished(gen message.Generation, call message.ItemToolCall, isError bool)
	TurnEnded(gen message.Generation, reason ExitReason)
}

// TurnOutcome is what a TurnEngine returns when a turn ends.
type TurnOutcome struct {
	Chain      ChainID
	Reason     ExitReason
	Generation message.Generation
	// Usage is the accumulated provider usage for the turn (all requests).
	Usage Usage
}

// Provider is one model wire adapter.
type Provider interface {
	Stream(ctx context.Context, req *Request) (Stream, error)
}

// Request is a model request sent to a Provider.
type Request struct {
	Model      string
	WireFormat message.WireFormat
	Messages   []message.Message
	System     []byte
	// Tools are the callable tool definitions. They are sent in the provider's
	// native tool field; omitting them makes the model emit text tool calls.
	Tools           []ToolDoc
	MaxRetries      int
	MaxOutputTokens int
	ReasoningEffort string
}

// Usage is the normalized provider usage across all wire families.
type Usage struct {
	InputTokens      int
	OutputTokens     int
	TotalTokens      int
	ReasoningTokens  int
	CacheReadTokens  int
	CacheWriteTokens int
}

// Delta is one streamed chunk.
type Delta struct {
	Text         string
	Reasoning    string
	ToolCall     *message.ItemToolCall
	FinishReason message.StopReason
	Usage        *Usage
}

// Stream yields model deltas.
type Stream interface {
	Next() (Delta, bool, error)
}

// SessionStore is the append-only session event log. It speaks the canonical
// message types from issue 0101 (message.SessionEvent / message.Projection).
type SessionStore interface {
	Append(ev message.SessionEvent) (Seq, error)
	Replay(from Seq) (message.Projection, error)
}

// Seq is a session event sequence number.
type Seq uint64

// ParallelSafety tells the registry whether a call may run concurrently.
type ParallelSafety int

const (
	ParallelSafe ParallelSafety = iota
	ParallelUnsafe
)

// ToolCall is one model tool call with its call-order index.
type ToolCall struct {
	ID    message.ToolCallID
	Name  string
	Args  json.RawMessage
	Index int
}

// Tool is one model-callable tool.
type Tool interface {
	Schema() json.RawMessage
	ParallelSafety(args json.RawMessage) ParallelSafety
	RequiresCapability() CapabilityMask
	IsReadOnly() bool
	RequiresUserInteraction() bool
	Invoke(ctx context.Context, args json.RawMessage) (*ToolResult, error)
}

// ToolResult is what a Tool returns to the model.
type ToolResult struct {
	ID      message.ToolCallID
	Name    string
	Content string
	IsError bool
	// StopTurn asks the engine to end the turn with this reason after the tool
	// batch is committed. It is how a tool can be terminal without aborting.
	StopTurn ExitKind
	// FollowUps are messages injected after the tool result, before the next
	// request (grok's ToolCallResult.follow_ups, local tools only).
	FollowUps []message.Message
	// Reminders are advisory notes appended to the model-visible content.
	Reminders []string
}

// ToolCatalog is implemented by registries that can describe their tools. The
// prompt assembler uses it to inject schemas; it is optional so small registries
// stay cheap.
type ToolCatalog interface {
	Catalog() []ToolDoc
}

// ToolRegistry executes a batch and returns results in call-index order.
type ToolRegistry interface {
	ExecuteBatch(ctx context.Context, calls []ToolCall) ([]ToolResult, error)
	KnownNames() []string
}

// ProgressRegistry is the optional registry extension that streams mid-call
// progress frames. A registry without it still runs every tool; the caller
// just gets no progress.
type ProgressRegistry interface {
	ExecuteBatchWithProgress(ctx context.Context, calls []ToolCall, gen message.Generation, sink ProgressSink) ([]ToolResult, error)
}

// ToolRegistrar lets a built-in tool plugin publish its tools into the registry.
type ToolRegistrar interface {
	Register(name string, tool Tool) error
}

// ToolGuardSetter lets a plan/todo plugin install a pre-execution write guard,
// replacing any existing guard.
type ToolGuardSetter interface {
	SetWriteGuard(func(context.Context, ToolCall, Tool) error)
}

// ToolGuardAdder appends a guard so independent policies compose: every guard
// must pass. The approval policy uses it to avoid replacing the plan gate.
type ToolGuardAdder interface {
	AddWriteGuard(func(context.Context, ToolCall, Tool) error)
}

// ToolShapeSetter lets the output plugin install the post-execution shaper. It
// runs after redaction so a spilled copy never contains a secret.
type ToolShapeSetter interface {
	SetShaper(func(context.Context, *ToolResult) *ToolResult)
}

// Compactor compresses conversation history (issue 0202). Compact runs before
// every provider request and is pure with respect to its input: it returns the
// view to send and never mutates the caller's history. A nil outcome means the
// context already fits.
type Compactor interface {
	Compact(ctx context.Context, msgs []message.Message) (*CompactOutcome, error)
}

// RuntimeState is host-owned live state re-injected after compaction. Without
// it the model forgets that a background job, a pending todo or a subagent is
// still in flight, and either duplicates the work or never polls it.
type RuntimeState struct {
	Jobs      []string // one line per running background job
	Todos     []string // one line per pending or in-progress todo
	Subagents []string // one line per running subagent
}

// Empty reports whether nothing is in flight.
func (r RuntimeState) Empty() bool {
	return len(r.Jobs) == 0 && len(r.Todos) == 0 && len(r.Subagents) == 0
}

// RuntimeStateCompactor is implemented by a compactor that can render live host
// state into the post-compaction view.
type RuntimeStateCompactor interface {
	SetRuntimeState(func() RuntimeState)
}

// CompactOutcome is the result of one compaction decision.
type CompactOutcome struct {
	// Messages is the view to send. It is only used when Event is nil; when
	// Event is set the caller re-derives messages from its durable log.
	Messages []message.Message
	// Event is set when a compaction was committed; nil means "nothing to do".
	Event *CompactionEvent
}

// CompactionEvent is the durable record of one compaction.
type CompactionEvent struct {
	Summary      string         `json:"summary"`
	RuntimeState string         `json:"runtime_state,omitempty"`
	FirstKept    int            `json:"first_kept"`
	TokensBefore int            `json:"tokens_before"`
	TokensAfter  int            `json:"tokens_after"`
	Trigger      string         `json:"trigger"`
	Mode         string         `json:"mode"`
	Level        int            `json:"level,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
	Usage        Usage          `json:"usage,omitempty"`
}

// TokenMeter is the single source of truth for context occupancy (projection)
// and provider usage (accounts), issue 0201. Implementations are goroutine-safe.
//
// The two readings never mix: Projected is an estimate used to trigger
// compaction and budgets, while Observe carries provider-reported usage and is
// the only input to Usage. An estimate is never written to an account.
type TokenMeter interface {
	// CountText estimates tokens for text without touching any account.
	CountText(text string) int
	// Projected returns the predicted occupancy of the next request for model.
	Projected(msgs []message.Message, model string) Projection
	// Warnings returns the waterlines newly crossed by p, each at most once.
	Warnings(p Projection) []UsageWarning
	// Observe records one provider call's authoritative usage.
	Observe(ctx context.Context, o UsageObservation) error
	// Prime sets an anchor from an exact provider count (count_tokens). It is
	// authoritative but not billed, so it never touches the account.
	Prime(tokens uint64, model string) Projection
	// WantsExact reports whether the estimate is close enough to the window
	// that an exact provider count is worth the extra request.
	WantsExact(p Projection) bool
	// NoteCompaction marks the cache as rebuilt. It keeps the usage anchor: the
	// surface reprice already accounts for the smaller context.
	NoteCompaction()
	// Budget reports WF4110 when the next request would exceed a configured cap.
	Budget(ctx context.Context) error
	// Invalidate drops the projection anchor after a model switch or rewind.
	Invalidate(reason string)
}

// Projection is the predicted occupancy of the next request.
type Projection struct {
	// Tokens is the projection: the provider anchor plus the signed reprice of
	// the current surface relative to the surface that produced the anchor.
	Tokens uint64
	// UsageTokens is the anchor's provider-reported total.
	UsageTokens uint64
	// SurfaceDelta is the signed message-price change since the anchor. It is
	// negative after a compaction shrinks the context.
	SurfaceDelta int64
	// Stale means no reusable anchor exists (fresh session, model switch,
	// rewind, or reset).
	Stale bool
	// Window is the context window the projection is measured against.
	Window uint64
}

// UsageObservation is one provider call's authoritative usage.
type UsageObservation struct {
	Model string
	Usage Usage
	// MainLoop separates the primary loop from auxiliary calls (compaction,
	// branch summaries, titles). Only MainLoop feeds the session account.
	MainLoop bool
	// Side names the auxiliary call kind when MainLoop is false.
	Side string
}

// UsageWarning is one threshold crossing (70% / 90% by default).
type UsageWarning struct {
	Percent int
	Tokens  uint64
	Window  uint64
}

// TokenCounter returns the provider's exact prompt token count for a request
// without generating output (Anthropic POST /v1/messages/count_tokens). It is
// optional: providers without such an endpoint leave it unimplemented.
type TokenCounter interface {
	CountTokens(ctx context.Context, model string, system []byte, msgs []message.Message) (uint64, error)
}

// MemoryStore stores notes across sessions.
type MemoryStore interface {
	Search(ctx context.Context, q MemoryQuery) ([]MemoryHit, error)
	Propose(ctx context.Context, m MemoryWrite) error
}

// MemoryQuery is a memory search query.
type MemoryQuery struct{ Text string }

// MemoryHit is one memory search result.
type MemoryHit struct{ Text string }

// SessionSearch finds past sessions by title and prompt text (issue 0204).
type SessionSearch interface {
	SearchSessions(ctx context.Context, q SessionQuery) ([]SessionHit, error)
	ReindexSessions(ctx context.Context) (SessionReindexReport, error)
}

// SessionQuery is a session search request.
type SessionQuery struct {
	Text   string
	Cwd    *string
	Limit  int
	Offset int
}

// SessionHit is one session search result.
type SessionHit struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title"`
	UpdatedAt int64  `json:"updated_at"`
	// Rank is -bm25: larger is better.
	Rank    float64 `json:"rank"`
	Snippet string  `json:"snippet,omitempty"`
}

// SessionReindexReport says what a session reindex covered.
type SessionReindexReport struct {
	// Scanned is the number of durable session files seen.
	Scanned int
	// Indexed is the number of rows now present.
	Indexed int
	// Updated is the number of rows whose content changed.
	Updated int
	// Unchanged is the number of rows skipped because mtime, size and hash
	// still matched.
	Unchanged int
	// Deleted is the number of rows removed because the session file is gone.
	Deleted  int
	Duration time.Duration
}

// MemoryWrite is a proposed memory write.
type MemoryWrite struct{ Text string }

// Hook observes lifecycle events and may veto a tool call.
type Hook interface {
	On(ctx context.Context, ev HookEvent) (HookOutcome, error)
}

// HookEvent is one lifecycle event delivered to hooks.
type HookEvent struct{ Name string }

// HookOutcome is a hook's decision.
type HookOutcome struct {
	Block        bool
	UpdatedInput json.RawMessage
}

// SecretRedactor replaces secrets with stable placeholders. Redact is the
// model-facing direction; Restore is only for writing back to the user.
type SecretRedactor interface {
	Redact(s string) string
	Restore(s string) (string, error)
	// Counts returns hits per kind. It never contains the matched text.
	Counts() map[string]int
}

// SecretRegistrar teaches a redactor an exact value it did not derive from its
// own detectors (for example a credential-store entry). origin must be a
// non-secret label such as "credential:openai/main"; the value is never logged.
type SecretRegistrar interface {
	RegisterSecret(value, origin string)
}

// SecretOriginResolver lets a store restore placeholders that belong to it. The
// redactor only persists the origin label, so Restore asks the owning store for
// the value instead of keeping secrets in the vault.
type SecretOriginResolver interface {
	RegisterOriginResolver(prefix string, fn func(ref string) (string, bool))
}

// SkillSource discovers SKILL.md definitions.
type SkillSource interface {
	Discover(ctx context.Context) ([]Skill, error)
}

// Skill is one discovered skill.
type Skill struct{ Name string }

// RewindStore checkpoints and restores session state.
type RewindStore interface {
	Checkpoint(ctx context.Context) error
}

// SubagentRuntime spawns and supervises subagents.
type SubagentRuntime interface {
	Spawn(ctx context.Context, req SpawnRequest) (SubagentID, error)
}

// SpawnRequest asks a subagent to run.
type SpawnRequest struct{ Prompt string }

// SubagentID identifies a subagent.
type SubagentID string

// WorkflowEngine runs a restricted-AST workflow.
type WorkflowEngine interface {
	Run(ctx context.Context, script string) (WorkflowResult, error)
}

// WorkflowResult is a workflow outcome.
type WorkflowResult struct{ Value string }

// Scheduler manages cron jobs and goals.
type Scheduler interface {
	Add(ctx context.Context, job Job) (JobID, error)
}

// Job is a scheduled job.
type Job struct{ Name string }

// JobID identifies a job.
type JobID string

// Interop exposes a non-interactive surface (SDK, ACP, headless).
type Interop interface {
	Serve(ctx context.Context) error
}

// ControlOp is the headless typed-operation interface (issue 0004).
type ControlOp interface {
	Spec() OpSpec
	Invoke(ctx context.Context, args json.RawMessage) (any, error)
}

// OpSpec describes one control operation.
type OpSpec struct {
	ID string
}

// Kernel marks core.* plugins. Kernel plugins are always enabled and cannot be disabled.
type Kernel interface{ isKernel() }
