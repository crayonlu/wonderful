package message

import (
	"fmt"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// MessageError is the typed error type of this package.
type MessageError = wfcore.WFError

func errUnpairedToolCall(ids []ToolCallID) *wfcore.WFError {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
	}
	return &wfcore.WFError{Code: wfcore.WF4001, Op: "unpaired_tool_call",
		Msg:  fmt.Sprintf("tool call(s) without a matching ToolResult: %s", strings.Join(parts, ", ")),
		Hint: "every ToolCall must have exactly one ToolResult in the same turn"}
}

func errDuplicateOrOrphanResult(id ToolCallID) *wfcore.WFError {
	return &wfcore.WFError{Code: wfcore.WF4002, Op: "duplicate_tool_result",
		Msg:  fmt.Sprintf("tool result %q has no open ToolCall or is duplicated", id),
		Hint: "each ToolCall has exactly one ToolResult, matched by id"}
}

func errSystemPrefixDrift() *wfcore.WFError {
	return &wfcore.WFError{Code: wfcore.WF4003, Op: "system_prefix_drift",
		Msg: "system prompt bytes changed between snapshots", Hint: "SystemPrompt is frozen; later compaction must not rewrite it"}
}

func errStaleGeneration(got, want Generation) *wfcore.WFError {
	return &wfcore.WFError{Code: wfcore.WF4004, Op: "stale_generation",
		Msg:  fmt.Sprintf("generation %d is not valid for current turn generation %d", got, want),
		Hint: "stale deltas belong to an older turn; message layer only validates, never drops"}
}

func errBuilderDone() error { return fmt.Errorf("message: TurnBuilder already finished") }
