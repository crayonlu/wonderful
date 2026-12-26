// Package message is the canonical message model of wonderful (issue 0101).
//
// Every downstream module — engine, provider, event bus, session log, compactor —
// reads and writes exactly these types. Provider-native wire formats
// (OpenAI-compatible, Anthropic Messages, ...) live behind the Codec interface.
//
// This package only parses and carries messages. It never drops, filters,
// reorders, compresses or summarises: those belong to later issues (0202 ...).
package message

import (
	"encoding/json"
	"strings"
)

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

// Content is one canonical content block. It is a superset of what every wire
// family can produce: text, image/file/audio media, refusal, and an opaque
// provider-options bag for family-specific fields we only pass through.
type Content struct {
	Type            string         `json:"type,omitempty"` // text | image | file | audio | refusal | reasoning | unknown
	Text            string         `json:"text,omitempty"`
	MediaType       string         `json:"media_type,omitempty"`
	Data            []byte         `json:"data,omitempty"`
	URL             string         `json:"url,omitempty"`
	Filename        string         `json:"filename,omitempty"`
	ProviderOptions map[string]any `json:"provider_options,omitempty"`
}

// AssistantBlock is one block of assistant content (text, reasoning/thinking,
// refusal, ...). Signature carries Anthropic/Bedrock thinking signatures.
type AssistantBlock struct {
	Type            string         `json:"type,omitempty"`
	Text            string         `json:"text,omitempty"`
	Signature       string         `json:"signature,omitempty"`
	ProviderOptions map[string]any `json:"provider_options,omitempty"`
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
	// Attachments are inline image references (0207). The bytes are the
	// downscaled, encoded form that was sent to the provider, so replay can
	// rebuild the exact image parts without touching the original file.
	Attachments []ImageRef `json:"attachments,omitempty"`
	// SyntheticReason marks harness-injected user messages that are not a user
	// task (runtime context, system reminders, compaction metadata). Producers
	// set it instead of relying on ad-hoc IDs, so consumers like continue and
	// compaction can skip them uniformly (issue 0205 reminder-kind tail).
	SyntheticReason string `json:"synthetic_reason,omitempty"`
}

// SyntheticReason values for ItemUser.
const (
	SyntheticRuntimeContext = "RuntimeContext"
	SyntheticSystemReminder = "SystemReminder"
	SyntheticCompaction     = "Compaction"
)

// IsSyntheticUser reports whether u was injected by the harness rather than
// typed by the user. It accepts both the typed reason and the legacy IDs of
// persisted logs written before SyntheticReason existed.
func IsSyntheticUser(u ItemUser) bool {
	if u.SyntheticReason != "" {
		return true
	}
	return u.ID == "runtime-context" || u.ID == "runtime-state" || u.ID == "guard" || strings.HasPrefix(string(u.ID), "hook-")
}

// ImageRef is one persisted image attachment (issue 0207).
type ImageRef struct {
	// Sha256 is the hex digest of Bytes.
	Sha256       string `json:"sha256"`
	Mime         string `json:"mime"`
	Bytes        []byte `json:"bytes"`
	OriginalPath string `json:"original_path,omitempty"`
	Width        uint32 `json:"width"`
	Height       uint32 `json:"height"`
	// PdfPage is set when the image came from a PDF page (1-indexed).
	PdfPage *uint16 `json:"pdf_page,omitempty"`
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

// ItemUnknown is the forward-compatible escape hatch: an unknown provider block is
// carried verbatim (provider + kind + raw JSON), never dropped.
type ItemUnknown struct {
	Provider string          `json:"provider"`
	Kind     string          `json:"kind"`
	Raw      json.RawMessage `json:"raw"`
	Gen      Generation      `json:"gen"`
}

func (ItemUser) item()       {}
func (ItemAssistant) item()  {}
func (ItemToolCall) item()   {}
func (ItemToolResult) item() {}
func (ItemSummary) item()    {}
func (ItemUnknown) item()    {}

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
