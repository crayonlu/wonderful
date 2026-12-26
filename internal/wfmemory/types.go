// Package wfmemory implements the memory.markdown-fts store (issue 0203):
// Markdown files are the truth, SQLite is a rebuildable index, and every
// model-originated write goes through an inbox that a human accepts or rejects.
package wfmemory

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Scope is the memory layer a proposal or entry belongs to.
type Scope string

const (
	ScopeUser    Scope = "user"
	ScopeProject Scope = "project"
	ScopeSession Scope = "session"
)

// Action is the kind of change a proposal asks for.
type Action string

const (
	ActionAdd    Action = "add"
	ActionUpdate Action = "update"
	ActionDelete Action = "delete"
	ActionNone   Action = "none"
)

// Status is a proposal's lifecycle state.
type Status string

const (
	StatusPending  Status = "pending"
	StatusAccepted Status = "accepted"
	StatusRejected Status = "rejected"
)

// Actor records who changed the truth.
type Actor string

const (
	ActorUser   Actor = "user"
	ActorModel  Actor = "model"
	ActorSystem Actor = "system"
)

// Config is the memory store configuration.
type Config struct {
	// Root holds user/session memory and the index.
	Root string `toml:"root"`
	// ProjectDir is the project-scope directory (may be committed).
	ProjectDir string `toml:"project_dir"`
	// SessionID isolates the session scope.
	SessionID string `toml:"session_id"`

	AutoWrite    bool  `toml:"auto_write"`
	MaxLines     int   `toml:"max_lines"`
	MaxBytes     int   `toml:"max_bytes"`
	InboxTTLDays int   `toml:"inbox_ttl_days"`
	ScopeDefault Scope `toml:"scope_default"`

	// Search carries the vector adapter switch from the shared
	// [plugins.options.memory.search] table (BF-0204-VECTOR).
	Search SearchConfig `toml:"search"`
}

// VectorConfig configures the optional vector retrieval adapter. Disabled by
// default: the index then has no vector table and no embedding request is made.
type VectorConfig struct {
	Enabled   bool    `toml:"enabled"`
	Endpoint  string  `toml:"endpoint"` // OpenAI-compatible /embeddings URL
	Model     string  `toml:"model"`
	APIKeyEnv string  `toml:"api_key_env"`
	MinScore  float64 `toml:"min_score"` // cosine floor; default 0.2
}

// SearchConfig is the [plugins.options.memory.search] table as seen by the
// memory store; memory.search reads its own keys from the same table.
type SearchConfig struct {
	Vector VectorConfig `toml:"vector"`
}

// DefaultConfig returns the issue defaults.
func DefaultConfig() Config {
	return Config{
		MaxLines:     200,
		MaxBytes:     25_000,
		InboxTTLDays: 30,
		ScopeDefault: ScopeUser,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.MaxLines <= 0 {
		c.MaxLines = d.MaxLines
	}
	if c.MaxBytes <= 0 {
		c.MaxBytes = d.MaxBytes
	}
	if c.InboxTTLDays <= 0 {
		c.InboxTTLDays = d.InboxTTLDays
	}
	if c.ScopeDefault == "" {
		c.ScopeDefault = d.ScopeDefault
	}
	if c.Root == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			c.Root = filepath.Join(home, ".wonderful", "memory")
		}
	}
	if c.ProjectDir == "" && c.Root != "" {
		c.ProjectDir = filepath.Join(c.Root, "project")
	}
	if c.Search.Vector.MinScore == 0 {
		c.Search.Vector.MinScore = 0.2
	}
	return c
}

// Proposal is one pending change proposed by the model.
type Proposal struct {
	ID        string    `json:"id"`
	Scope     Scope     `json:"scope"`
	Action    Action    `json:"action"`
	Target    string    `json:"target,omitempty"`
	Text      string    `json:"text,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	TS        time.Time `json:"ts"`
	Status    Status    `json:"status"`
	DecidedTS time.Time `json:"decided_ts,omitempty"`
	// Expired is computed on read from inbox_ttl_days; it is never persisted.
	Expired bool `json:"expired,omitempty"`
}

// Hit is one search result.
type Hit struct {
	Scope Scope  `json:"scope"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Rank  int    `json:"rank"`
}

// Event is one audit row.
type Event struct {
	ID        int64     `json:"id"`
	TS        time.Time `json:"ts"`
	Actor     Actor     `json:"actor"`
	Op        Action    `json:"op"`
	Path      string    `json:"path"`
	BeforeSHA string    `json:"before_sha,omitempty"`
	AfterSHA  string    `json:"after_sha,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
}

// ReindexReport describes what a rebuild saw.
type ReindexReport struct {
	Scopes   []Scope       `json:"scopes"`
	Files    int           `json:"files"`
	Entries  int           `json:"entries"`
	Duration time.Duration `json:"duration"`
}

// Entry is one indexable row derived from a Markdown file.
type Entry struct {
	Scope Scope
	Path  string // relative to the scope directory
	Line  int
	Title string
	Body  string
	// Norm overrides the dedup key when Body includes framing (a title header).
	Norm string
}

func (s Scope) valid() bool {
	switch s {
	case ScopeUser, ScopeProject, ScopeSession:
		return true
	}
	return false
}

func (a Action) valid() bool {
	switch a {
	case ActionAdd, ActionUpdate, ActionDelete, ActionNone:
		return true
	}
	return false
}

func invalidScope(s Scope) error {
	return &wfcore.WFError{Code: wfcore.WF4302, Op: "invalid_scope", Msg: fmt.Sprintf("unknown scope %q", s)}
}
