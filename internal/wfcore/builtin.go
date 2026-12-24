package wfcore

// CoreRegistryID is the plugin id of the kernel itself.
const CoreRegistryID PluginID = "core.registry"

// CoreControlID is the headless control surface; required and not disableable in
// the headless profile (issue 0004).
const CoreControlID PluginID = "core.control"

// registryPlugin is the built-in core.registry kernel plugin. It is always enabled
// and cannot be disabled (KindKernel).
type registryPlugin struct{}

func (registryPlugin) Meta() PluginMeta {
	return PluginMeta{
		ID:      CoreRegistryID,
		Version: "0.0.0",
		Kind:    KindKernel,
		ABI:     PluginABI,
	}
}

func (registryPlugin) Init(*PluginCtx) error { return nil }
func (registryPlugin) Shutdown()             {}

func registerCoreRegistry() {
	Register(PluginRegistration{
		Meta: func() PluginMeta { return registryPlugin{}.Meta() },
		New:  func() Plugin { return registryPlugin{} },
	})
}

func init() { registerCoreRegistry() }
