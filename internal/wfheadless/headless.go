// Package wfheadless is the interop.headless contract (issue 0701): three
// output formats over one event stream, a terminal RunResult, and one exit-code
// mapping.
package wfheadless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// OutputFormat is the CLI output contract.
type OutputFormat string

const (
	FormatPlain      OutputFormat = "plain"
	FormatJSON       OutputFormat = "json"
	FormatStreamJSON OutputFormat = "stream-json"
)

// StopReason is the terminal reason exposed to scripts.
type StopReason string

const (
	StopReasonStop           StopReason = "stop"
	StopReasonInterrupted    StopReason = "interrupted"
	StopReasonError          StopReason = "error"
	StopReasonBudgetExceeded StopReason = "budget_exceeded"
	StopReasonMaxTurns       StopReason = "max_turns"
	StopReasonPlanAwaiting   StopReason = "plan_awaiting_approval"
	StopReasonTruncated      StopReason = "truncated"
)

// Usage is the terminal token accounting.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens,omitempty"`
	CachedTokens int `json:"cached_tokens,omitempty"`
}

// RunResult is the terminal object for every format.
type RunResult struct {
	Schema     string     `json:"schema"`
	SessionID  string     `json:"session_id"`
	StopReason StopReason `json:"stop_reason"`
	ExitCode   int        `json:"exit_code"`
	Text       string     `json:"text"`
	Usage      Usage      `json:"usage"`
	// PlanApproved is present only for plan runs: false means the run stopped
	// at the approval gate.
	PlanApproved *bool `json:"plan_approved,omitempty"`
}

// ParseOutputFormat accepts exactly plain/json/stream-json.
func ParseOutputFormat(s string) (OutputFormat, error) {
	switch OutputFormat(s) {
	case FormatPlain, FormatJSON, FormatStreamJSON:
		return OutputFormat(s), nil
	default:
		return "", &wfcore.WFError{Code: wfcore.WF8001, Op: "unknown_output_format",
			Msg: fmt.Sprintf("unknown output format %q", s), Hint: "plain | json | stream-json"}
	}
}

// StopReasons lists every protocol stop reason, so tests can prove the exit
// code table is exhaustive.
func StopReasons() []StopReason {
	return []StopReason{
		StopReasonStop, StopReasonError, StopReasonBudgetExceeded,
		StopReasonMaxTurns, StopReasonPlanAwaiting, StopReasonInterrupted,
		StopReasonTruncated,
	}
}

// ExitCode is the single mapping from stop_reason to process exit code.
func ExitCode(r StopReason) int {
	switch r {
	case StopReasonStop:
		return 0
	case StopReasonError:
		return 1
	case StopReasonBudgetExceeded:
		return 2
	case StopReasonMaxTurns:
		return 3
	case StopReasonTruncated:
		// A truncated answer is not complete; scripts must be able to detect it.
		return 4
	case StopReasonPlanAwaiting:
		// A submitted-but-unapproved plan is a successful, well-defined stop:
		// the harness did what it was asked and is waiting for a human.
		return 0
	case StopReasonInterrupted:
		return 130
	default:
		return 1
	}
}

// StopReasonFromExit maps an engine exit kind to the protocol stop reason.
func StopReasonFromExit(k wfcore.ExitKind) StopReason {
	switch k {
	case wfcore.ExitStop:
		return StopReasonStop
	case wfcore.ExitInterrupted:
		return StopReasonInterrupted
	case wfcore.ExitMaxTurns:
		return StopReasonMaxTurns
	case wfcore.ExitBudgetExceeded:
		return StopReasonBudgetExceeded
	case wfcore.ExitPlanAwaitingApproval:
		return StopReasonPlanAwaiting
	case wfcore.ExitTruncated:
		return StopReasonTruncated
	case wfcore.ExitError, wfcore.ExitPausedByGuard, "":
		return StopReasonError
	default:
		return StopReasonError
	}
}

// Writer serializes one run's event stream according to OutputFormat.
type Writer struct {
	mu           sync.Mutex
	format       OutputFormat
	w            io.Writer
	seq          int
	text         strings.Builder
	sessionID    string
	planApproved *bool
}

// NewWriter creates a format writer.
func NewWriter(format OutputFormat, w io.Writer, sessionID string) *Writer {
	return &Writer{format: format, w: w, sessionID: sessionID}
}

// SetPlanApproved records the plan gate outcome for the terminal RunResult.
func (w *Writer) SetPlanApproved(v bool) { w.mu.Lock(); w.planApproved = &v; w.mu.Unlock() }

// OnAgent implements wfcore.EventSink.
func (w *Writer) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if d, ok := ev.(wfcore.TextDelta); ok {
		w.text.WriteString(d.Text)
	}
	if w.format != FormatStreamJSON {
		return nil
	}
	b, err := wfcore.MarshalAgentEvent(ev)
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF8002, Op: "event_serialize", Msg: err.Error()}
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return &wfcore.WFError{Code: wfcore.WF8002, Op: "event_serialize", Msg: err.Error()}
	}
	m["seq"] = w.seq
	w.seq++
	line, err := json.Marshal(m)
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF8002, Op: "event_serialize", Msg: err.Error()}
	}
	_, err = fmt.Fprintln(w.w, string(line))
	return err
}

// Result writes the terminal record and returns it.
func (w *Writer) Result(reason StopReason, usage Usage) (RunResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := RunResult{
		Schema: wfcore.EventSchema, SessionID: w.sessionID, StopReason: reason,
		ExitCode: ExitCode(reason), Text: w.text.String(), Usage: usage,
		PlanApproved: w.planApproved,
	}
	switch w.format {
	case FormatPlain:
		_, err := fmt.Fprintln(w.w, r.Text)
		return r, err
	case FormatJSON:
		b, err := json.Marshal(r)
		if err != nil {
			return r, err
		}
		_, err = fmt.Fprintln(w.w, string(b))
		return r, err
	default: // stream-json
		m := map[string]any{
			"schema": wfcore.EventSchema, "seq": w.seq, "type": "run_result",
			"stop_reason": r.StopReason, "exit_code": r.ExitCode,
			"session_id": r.SessionID, "usage": r.Usage, "text": r.Text,
		}
		if r.PlanApproved != nil {
			m["plan_approved"] = *r.PlanApproved
		}
		b, err := json.Marshal(m)
		if err != nil {
			return r, err
		}
		w.seq++
		_, err = fmt.Fprintln(w.w, string(b))
		return r, err
	}
}

// Text returns the collected final text.
func (w *Writer) Text() string { w.mu.Lock(); defer w.mu.Unlock(); return w.text.String() }
