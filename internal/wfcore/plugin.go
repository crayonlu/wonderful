// Package wfcore is the wonderful kernel: plugin contracts, the registry and the
// invariants everything else builds on. It depends on no harness-specific package.
package wfcore

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

// PluginID is a stable dotted id such as "core.config", "engine.default", "tool.shell".
type PluginID string

// PluginABI is the current capability-interface ABI version. A PluginMeta.ABI that
// differs is a hard WF1005 at resolve time.
const PluginABI uint32 = 1

// PluginKind is the fixed, versioned capability kind. There is exactly one Go
// interface per kind (see capabilities.go). Kernel is reserved for the core.*
// plugins that cannot be disabled.
type PluginKind string

const (
	KindTurnEngine       PluginKind = "turn-engine"
	KindProvider         PluginKind = "provider"
	KindSessionStore     PluginKind = "session-store"
	KindTool             PluginKind = "tool"
	KindContextEngine    PluginKind = "context-engine"
	KindTokenMeter       PluginKind = "token-meter"
	KindPromptAssembler  PluginKind = "prompt-assembler"
	KindAttachmentSource PluginKind = "attachment-source"
	KindMemoryStore      PluginKind = "memory-store"
	KindMemorySearch     PluginKind = "memory-search"
	KindHook             PluginKind = "hook"
	KindSandbox          PluginKind = "sandbox"
	KindApprovalPolicy   PluginKind = "approval-policy"
	KindMcpClient        PluginKind = "mcp-client"
	KindTelemetrySink    PluginKind = "telemetry-sink"
	KindSecretRedactor   PluginKind = "secret-redactor"
	KindSkillSource      PluginKind = "skill-source"
	KindRewindStore      PluginKind = "rewind-store"
	KindSubagentRuntime  PluginKind = "subagent-runtime"
	KindWorkflowEngine   PluginKind = "workflow-engine"
	KindTeamBoard        PluginKind = "team-board"
	KindScheduler        PluginKind = "scheduler"
	KindInterop          PluginKind = "interop"
	KindControlInterface PluginKind = "control-interface"
	KindCredentialStore  PluginKind = "credential-store"
	KindKernel           PluginKind = "kernel"
)

// AllPluginKinds is the complete, fixed list of plugin kinds.
func AllPluginKinds() []PluginKind {
	return []PluginKind{
		KindTurnEngine, KindProvider, KindSessionStore, KindTool, KindContextEngine, KindTokenMeter, KindPromptAssembler, KindAttachmentSource,
		KindMemoryStore, KindMemorySearch, KindHook, KindSandbox, KindApprovalPolicy, KindMcpClient,
		KindTelemetrySink, KindSecretRedactor, KindSkillSource, KindRewindStore,
		KindSubagentRuntime, KindWorkflowEngine, KindTeamBoard, KindScheduler, KindInterop,
		KindControlInterface, KindCredentialStore, KindKernel,
	}
}

func (k PluginKind) String() string { return string(k) }

// CapabilityMask is the union of capabilities a plugin declares in PluginMeta.Features.
// It is the only source of truth for what the plugin's capability handles may do.
type CapabilityMask uint16

const (
	CapFSRead CapabilityMask = 1 << iota
	CapFSWrite
	CapNetEgress
	CapProcSpawn
	CapSecrets
	CapRemoteModel
)

// These aliases mirror the names used in docs/003.
const (
	FS_READ      = CapFSRead
	FS_WRITE     = CapFSWrite
	NET_EGRESS   = CapNetEgress
	PROC_SPAWN   = CapProcSpawn
	SECRETS      = CapSecrets
	REMOTE_MODEL = CapRemoteModel
)

// Has reports whether all bits of want are present in m.
func (m CapabilityMask) Has(want CapabilityMask) bool { return m&want == want }

var capabilityNames = []struct {
	bit  CapabilityMask
	name string
}{
	{CapFSRead, "fs_read"}, {CapFSWrite, "fs_write"}, {CapNetEgress, "net_egress"},
	{CapProcSpawn, "proc_spawn"}, {CapSecrets, "secrets"}, {CapRemoteModel, "remote_model"},
}

// Names returns the sorted lowercase names of the bits set (stable for manifests).
func (m CapabilityMask) Names() []string {
	out := make([]string, 0, len(capabilityNames))
	for _, n := range capabilityNames {
		if m.Has(n.bit) {
			out = append(out, n.name)
		}
	}
	sort.Strings(out)
	return out
}

// PluginMeta describes one plugin. It is the compile-time manifest of that plugin.
type PluginMeta struct {
	ID               PluginID
	Version          string
	Kind             PluginKind
	Requires         []PluginID
	RequiresOptional []PluginID
	Features         CapabilityMask
	ABI              uint32
	Default          bool // marks the default implementation for its kind (see conflict rule)
	// ConfigSchema, when set, is the JSON Schema of
	// [plugins.options.<id>]. It must not contain secrets.
	ConfigSchema func() json.RawMessage
}

// Plugin is the one interface every capability implementation satisfies.
type Plugin interface {
	Meta() PluginMeta
	Init(cx *PluginCtx) error
	Shutdown()
}

// PluginRegistration is what a plugin package submits from init().
type PluginRegistration struct {
	Meta func() PluginMeta
	New  func() Plugin
}

var (
	registryMu sync.RWMutex
	registry   = map[PluginID]PluginRegistration{}
)

// Register adds a plugin registration to the process-wide compiled registry.
// It is meant to be called from a plugin package's init(); it never does I/O.
// A duplicate id is a programming error and panics loudly.
func Register(reg PluginRegistration) {
	if reg.Meta == nil || reg.New == nil {
		panic("wfcore.Register: Meta and New are required")
	}
	m := reg.Meta()
	if m.ID == "" {
		panic("wfcore.Register: empty PluginID")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registry[m.ID]; exists {
		panic(fmt.Sprintf("wfcore.Register: duplicate plugin id %q", m.ID))
	}
	registry[m.ID] = reg
}

// Registered returns all compiled registrations sorted by id. Callers get copies.
func Registered() []PluginRegistration {
	registryMu.RLock()
	defer registryMu.RUnlock()
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, string(id))
	}
	sort.Strings(ids)
	out := make([]PluginRegistration, 0, len(ids))
	for _, id := range ids {
		out = append(out, registry[PluginID(id)])
	}
	return out
}

// RegisteredMeta returns all compiled plugin metadata sorted by id.
func RegisteredMeta() []PluginMeta {
	regs := Registered()
	out := make([]PluginMeta, 0, len(regs))
	for _, r := range regs {
		out = append(out, r.Meta())
	}
	return out
}

func lookupRegistration(id PluginID) (PluginRegistration, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	r, ok := registry[id]
	return r, ok
}

// registrySnapshot is one consistent copy of the registry for a resolve pass.
func registrySnapshot() map[PluginID]PluginRegistration {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make(map[PluginID]PluginRegistration, len(registry))
	for k, v := range registry {
		out[k] = v
	}
	return out
}

// resetRegistryForTest clears the global registry and re-seeds the real builtins.
// It is only for package-internal tests (same-package *_test.go files).
func resetRegistryForTest() {
	registryMu.Lock()
	registry = map[PluginID]PluginRegistration{}
	registryMu.Unlock()
	registerCoreRegistry()
}
