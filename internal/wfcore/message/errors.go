package message

import (
	"fmt"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/internal/wferr"
)

// MessageError is the typed error type of this package.
type MessageError = wferr.WFError

func errUnpairedToolCall(ids []ToolCallID) *wferr.WFError {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
	}
	return &wferr.WFError{Code: wferr.WF4001, Op: "unpaired_tool_call",
		Msg:  fmt.Sprintf("tool call(s) without a matching ToolResult: %s", strings.Join(parts, ", ")),
		Hint: "every ToolCall must have exactly one ToolResult in the same turn"}
}

func errDuplicateOrOrphanResult(id ToolCallID) *wferr.WFError {
	return &wferr.WFError{Code: wferr.WF4002, Op: "duplicate_tool_result",
		Msg:  fmt.Sprintf("tool result %q has no open ToolCall or is duplicated", id),
		Hint: "each ToolCall has exactly one ToolResult, matched by id"}
}

func errSystemPrefixDrift() *wferr.WFError {
	return &wferr.WFError{Code: wferr.WF4003, Op: "system_prefix_drift",
		Msg: "system prompt bytes changed between snapshots", Hint: "SystemPrompt is frozen; later compaction must not rewrite it"}
}

func errStaleGeneration(got, want Generation) *wferr.WFError {
	return &wferr.WFError{Code: wferr.WF4004, Op: "stale_generation",
		Msg:  fmt.Sprintf("generation %d is not valid for current turn generation %d", got, want),
		Hint: "stale deltas belong to an older turn; message layer only validates, never drops"}
}

func errBuilderDone() error { return fmt.Errorf("message: TurnBuilder already finished") }
