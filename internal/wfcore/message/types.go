// Package message is the canonical message model of wonderful (issue 0101).
//
// Every downstream module — engine, provider, event bus, session log, compactor —
// reads and writes exactly these types. Provider-native wire formats
// (OpenAI-compatible, Anthropic Messages, ...) live behind the Codec interface.
//
// This package only parses and carries messages. It never drops, filters,
// reorders, compresses or summarises: those belong to later issues (0202 ...).
package message

import "encoding/json"

// MessageID is the stable id of a turn-level message.
type MessageID string

// ToolCallID links a ToolCall to its one ToolResult.
type ToolCallID string

// Generation is a monotonically increasing per-session turn generation.
type Generation uint64

// StopReason says why an assistant turn stopped.
type StopReason string

const (
	StopEndTurn StopReason = "end_turn"
	StopToolUse StopReason = "tool_use"
	StopLength  StopReason = "length"
	StopError   StopReason = "error"
	StopAborted StopReason = "aborted"
)

// Content is one text content block.
type Content struct {
	Text string `json:"text"`
}

// AssistantBlock is one block of assistant content.
type AssistantBlock struct {
	Text string `json:"text,omitempty"`
}

// JsonValue is a raw JSON value (tool arguments).
type JsonValue = json.RawMessage

// Item is the closed sum type of conversation items. Only this package can
// implement it (the unexported item() marker is the seal).
type Item interface{ item() }

// ItemUser is a user message.
type ItemUser struct {
	ID      MessageID  `json:"id"`
	Content []Content  `json:"content"`
	Gen     Generation `json:"gen"`
}

// ItemAssistant is an assistant message.
type ItemAssistant struct {
	ID      MessageID        `json:"id"`
	Content []AssistantBlock `json:"content"`
	Stop    StopReason       `json:"stop"`
	Gen     Generation       `json:"gen"`
}

// ItemToolCall is one tool call. ID is the ToolCallID used for pairing.
type ItemToolCall struct {
	ID        ToolCallID `json:"id"`
	Name      string     `json:"name"`
	Arguments JsonValue  `json:"arguments"`
	Gen       Generation `json:"gen"`
}

// ItemToolResult is the exactly-one result of a ToolCall, keyed by the same ID.
type ItemToolResult struct {
	ID      ToolCallID `json:"id"`
	Content []Content  `json:"content"`
	IsError bool       `json:"is_error"`
	Gen     Generation `json:"gen"`
}

// ItemSummary is reserved for later compaction (0202); the message layer never
// creates or drops one.
type ItemSummary struct {
	FirstKept int    `json:"first_kept"`
	Text      string `json:"text"`
}

func (ItemUser) item()       {}
func (ItemAssistant) item()  {}
func (ItemToolCall) item()   {}
func (ItemToolResult) item() {}
func (ItemSummary) item()    {}

// Message is the canonical message type used everywhere downstream.
type Message = Item

// Conversation is the validated view: frozen system prefix + turns.
type Conversation struct {
	System SystemPrompt
	Turns  []Turn
}

// Turn is one generation's ordered items.
type Turn struct {
	Gen   Generation
	Items []Item
}
