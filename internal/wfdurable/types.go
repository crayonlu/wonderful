// Package wfdurable is the storage-first core: one mutation line over a SQLite
// (or in-memory) log. Entries are immutable transcript facts, documents are
// typed mutable state, submissions are durable inputs, and every commit is
// atomic across all three.
package wfdurable

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// ConversationID, EntryID, SubmissionID and Seq are monotonic Record IDs.
type ConversationID uint64
type EntryID uint64
type SubmissionID uint64
type Seq uint64

// RootConversationID is the default conversation.
const RootConversationID ConversationID = 1

// Entry kinds written by the engine and plugins.
const (
	KindUser       = "user"
	KindAssistant  = "assistant"
	KindToolResult = "tool_result"
	KindTurnEnd    = "turn_end"
	KindSystem     = "system"
	KindReset      = "reset"
	KindCompaction = "compaction"
	KindRewind     = "rewind"
	KindTeam       = "team"
)

// Entry is one immutable transcript record. Model holds the exact canonical
// messages this entry contributes, so replay is byte-identical to what was sent.
type Entry struct {
	ID           EntryID
	Conversation ConversationID
	Kind         string
	Model        []message.Message
	Data         json.RawMessage
	Gen          message.Generation
	ByTask       string
	Seq          Seq
}

// Document is typed mutable state scoped to one conversation.
type Document struct {
	Conversation ConversationID
	Kind         string
	Version      uint32
	Value        json.RawMessage
	UpdatedSeq   Seq
}

// Submission is one durable input.
type Submission struct {
	ID           SubmissionID
	Conversation ConversationID
	RequestID    string
	Kind         string
	Content      string
	Status       string
	Seq          Seq
}

// Submission statuses.
const (
	StatusQueued     = "queued"
	StatusPlaced     = "placed"
	StatusDone       = "done"
	StatusUnanswered = "unanswered"
)

// MaxMigrations bounds the number of schema upgrade steps applied on open.
const MaxMigrations = 64

// PersistKind controls whether a commit is stored now or held for a later flush.
type PersistKind int

const (
	// PersistImmediate is the default: durable and visible before returning.
	PersistImmediate PersistKind = iota
	// PersistDeferred publishes to memory immediately and stores on flush.
	PersistDeferred
)

// CommitOptions is the optional per-commit policy.
type CommitOptions struct {
	Persist  PersistKind
	WithinMS int // deferred only: store by this deadline
}

// Commit is one atomic batch. Seq is assigned by the Session.
type Commit struct {
	Seq         Seq          `json:"seq"`
	TimeUnixMS  int64        `json:"time_ms"`
	Entries     []Entry      `json:"entries,omitempty"`
	Documents   []Document   `json:"documents,omitempty"`
	Submissions []Submission `json:"submissions,omitempty"`
}

// State is the materialized view loaded from storage.
type State struct {
	NextEntry      EntryID
	NextSubmission SubmissionID
	Seq            Seq
	Entries        []Entry
	Documents      []Document
	Submissions    []Submission
	// Truncated marks conversations whose older entries were not loaded.
	Truncated map[ConversationID]bool
}

// LoadOptions bounds the materialized view loaded at open.
type LoadOptions struct {
	TailPerConv int
	ContextOnly bool
}

// IncrementalStorage is the optional read path for bounded opens and paging.
type IncrementalStorage interface {
	Storage
	LoadIncremental(LoadOptions) (*State, error)
	EntriesBefore(conv ConversationID, before Seq, limit int) ([]Entry, error)
}

// Storage is the durable backend. Commit must be atomic: either the whole
// Commit survives a crash or none of it does.
type Storage interface {
	Load() (*State, error)
	Commit(*Commit) error
	Close() error
}

// TimeNow is replaceable in tests.
var TimeNow = time.Now

// wireItem tags the canonical message sum type for JSON.
type wireItem struct {
	Type string          `json:"type"`
	Item json.RawMessage `json:"item"`
}

// MarshalItems encodes the canonical message list with explicit type tags.
func MarshalItems(items []message.Message) ([]byte, error) {
	out := make([]wireItem, 0, len(items))
	for _, it := range items {
		tag := itemTag(it)
		if tag == "" {
			return nil, fmt.Errorf("wfdurable: unknown message item %T", it)
		}
		b, err := json.Marshal(it)
		if err != nil {
			return nil, err
		}
		out = append(out, wireItem{Type: tag, Item: b})
	}
	return json.Marshal(out)
}

// UnmarshalItems decodes the tagged message list.
func UnmarshalItems(b []byte) ([]message.Message, error) {
	if len(b) == 0 {
		return nil, nil
	}
	var wire []wireItem
	if err := json.Unmarshal(b, &wire); err != nil {
		return nil, err
	}
	out := make([]message.Message, 0, len(wire))
	for _, w := range wire {
		switch w.Type {
		case "user":
			var v message.ItemUser
			if err := json.Unmarshal(w.Item, &v); err != nil {
				return nil, err
			}
			out = append(out, v)
		case "assistant":
			var v message.ItemAssistant
			if err := json.Unmarshal(w.Item, &v); err != nil {
				return nil, err
			}
			out = append(out, v)
		case "tool_call":
			var v message.ItemToolCall
			if err := json.Unmarshal(w.Item, &v); err != nil {
				return nil, err
			}
			out = append(out, v)
		case "tool_result":
			var v message.ItemToolResult
			if err := json.Unmarshal(w.Item, &v); err != nil {
				return nil, err
			}
			out = append(out, v)
		case "summary":
			var v message.ItemSummary
			if err := json.Unmarshal(w.Item, &v); err != nil {
				return nil, err
			}
			out = append(out, v)
		case "unknown":
			var v message.ItemUnknown
			if err := json.Unmarshal(w.Item, &v); err != nil {
				return nil, err
			}
			out = append(out, v)
		default:
			return nil, fmt.Errorf("wfdurable: unknown message tag %q", w.Type)
		}
	}
	return out, nil
}

func itemTag(it message.Message) string {
	switch it.(type) {
	case message.ItemUser:
		return "user"
	case message.ItemAssistant:
		return "assistant"
	case message.ItemToolCall:
		return "tool_call"
	case message.ItemToolResult:
		return "tool_result"
	case message.ItemSummary:
		return "summary"
	case message.ItemUnknown:
		return "unknown"
	}
	return ""
}
