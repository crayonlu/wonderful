// Package wfcontrol implements core.control (issue 0004): the typed headless
// operation interface `wf.control.v1`. Every non-interactive surface (CLI verbs,
// JSON-RPC SDK, ACP) goes through Dispatch; no surface parses slash commands.
package wfcontrol

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// ControlSchema is the operation catalogue version.
const ControlSchema = "wf.control.v1"

// Error codes for the control surface (issue 0004).
const (
	CodeUnknownOp   wfcore.WFCode = "WF8101"
	CodeInvalidArgs wfcore.WFCode = "WF8102"
	CodeUnavailable wfcore.WFCode = "WF8103"
	CodeDenied      wfcore.WFCode = "WF8104"
)

// Surface is an exposure surface for an operation.
type Surface string

const (
	SurfaceCLI Surface = "cli"
	SurfaceSDK Surface = "sdk"
	SurfaceACP Surface = "acp"
)

// Capability is the permission an op requires before it may run.
type Capability string

const (
	CapNone      Capability = ""
	CapFSWrite   Capability = "fs-write"
	CapNet       Capability = "net-egress"
	CapProcSpawn Capability = "proc-spawn"
	CapSecrets   Capability = "secrets"
)

func (c Capability) mask() wfcore.CapabilityMask {
	switch c {
	case CapFSWrite:
		return wfcore.CapFSWrite
	case CapNet:
		return wfcore.CapNetEgress
	case CapProcSpawn:
		return wfcore.CapProcSpawn
	case CapSecrets:
		return wfcore.CapSecrets
	default:
		return 0
	}
}

// OpSpec describes one operation. It is the only metadata any surface needs to
// describe, validate and route a call.
type OpSpec struct {
	ID           string          `json:"id"`
	Summary      string          `json:"summary"`
	ArgsSchema   json.RawMessage `json:"args_schema"`
	ResultSchema json.RawMessage `json:"result_schema"`
	Mutates      bool            `json:"mutates"`
	Capability   Capability      `json:"capability,omitempty"`
	Owner        string          `json:"owner"`
	AvailableIn  []Surface       `json:"available_in"`
}

// ControlOp is an operation implementation.
type ControlOp interface {
	Spec() OpSpec
	Invoke(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error)
}

// ControlCtx is what an op is allowed to touch. Session may be nil for ops that
// do not need one (op.list, doctor.run, ...).
type ControlCtx struct {
	Session *wfdurable.Session
	Conv    wfdurable.ConversationID
	Caps    wfcore.CapabilityMask
	Surface Surface
	// ConfigPath is the effective configuration file, used by mcp.list and
	// hooks.list to enumerate configured extensions.
	ConfigPath string
	// Models lists configured model names (model.list).
	Models func() []string
	// Turn is an optional seam to a live engine; turn.* ops return WF8103 when
	// it is nil rather than pretending a turn happened.
	Turn func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error)
	// Plan is an optional seam to a live plan gate.
	Plan func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error)
	// Memory is an optional seam to the memory store.
	Memory func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error)
	// Schedule is an optional seam to the durable scheduler.
	Schedule func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error)
	// Workflow runs a workflow file.
	Workflow func(ctx context.Context, args json.RawMessage) (json.RawMessage, error)
	// Skills lists skills from the configured discovery roots.
	Skills func(ctx context.Context) (json.RawMessage, error)
	// Usage returns the token usage summary.
	Usage func(ctx context.Context) (json.RawMessage, error)
	// Compact runs compaction; nil makes context.compact unavailable.
	Compact func(ctx context.Context) (json.RawMessage, error)
}

// SessionEvent is one durable control fact appended by a mutating op.
type SessionEvent struct {
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
	Seq  uint64          `json:"-"`
}

// State is the replayable fold of all mutating control operations.
type State struct {
	Title     string `json:"title,omitempty"`
	Deleted   bool   `json:"deleted,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Thinking  string `json:"thinking,omitempty"`
	Goal      string `json:"goal,omitempty"`
	GoalState string `json:"goal_state,omitempty"`
	Imported  int    `json:"imported,omitempty"`
}

// ControlError is the structured error the wire format carries.
type ControlError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}
