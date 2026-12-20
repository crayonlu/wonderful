package wfcore

import "sync"

// PluginCtx is the only thing a plugin receives in Init. It carries the plugin's
// identity and declared capabilities and is where plugins publish their services
// (explicit injection — plugins never import each other or the engine).
type PluginCtx struct {
	id       PluginID
	features CapabilityMask

	mu     sync.RWMutex
	values []any
}

func newPluginCtx(meta PluginMeta) *PluginCtx {
	return &PluginCtx{id: meta.ID, features: meta.Features}
}

// ID returns the plugin's id.
func (c *PluginCtx) ID() PluginID { return c.id }

// Features returns the capability mask the plugin declared in PluginMeta.
func (c *PluginCtx) Features() CapabilityMask { return c.features }

// Provide publishes a service value to the running context. It is called from Init.
func (c *PluginCtx) Provide(v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.values = append(c.values, v)
}

// Values returns all services published so far (read-only snapshot).
func (c *PluginCtx) Values() []any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]any(nil), c.values...)
}

// Provide is the generic helper for PluginCtx.Provide: wfcore.Provide[T](cx, v).
func Provide[T any](cx *PluginCtx, v T) { cx.Provide(v) }

// Get returns the first published value of type T, if any.
func Get[T any](cx *PluginCtx) (T, bool) {
	var zero T
	for _, v := range cx.Values() {
		if t, ok := v.(T); ok {
			return t, true
		}
	}
	return zero, false
}

// require is the single CapabilityHandle boundary: a plugin can only use a
// capability whose bit it declared in PluginMeta.Features.
func (c *PluginCtx) require(bit CapabilityMask, name string) error {
	if !c.features.Has(bit) {
		return errCapabilityDenied(c.id, name)
	}
	return nil
}

// FSRead checks the FS_READ capability.
func (c *PluginCtx) FSRead() error { return c.require(CapFSRead, "fs_read") }

// FSWrite checks the FS_WRITE capability.
func (c *PluginCtx) FSWrite() error { return c.require(CapFSWrite, "fs_write") }

// Net checks the NET_EGRESS capability.
func (c *PluginCtx) Net() error { return c.require(CapNetEgress, "net_egress") }

// ProcSpawn checks the PROC_SPAWN capability.
func (c *PluginCtx) ProcSpawn() error { return c.require(CapProcSpawn, "proc_spawn") }

// Secrets checks the SECRETS capability.
func (c *PluginCtx) Secrets() error { return c.require(CapSecrets, "secrets") }

// RemoteModel checks the REMOTE_MODEL capability.
func (c *PluginCtx) RemoteModel() error { return c.require(CapRemoteModel, "remote_model") }
