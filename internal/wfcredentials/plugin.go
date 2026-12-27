package wfcredentials

import (
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in credentials plugin id.
const PluginID wfcore.PluginID = "credentials.file"

type credentialPlugin struct{}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&credentialPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &credentialPlugin{} },
	})
}

func (p *credentialPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindCredentialStore,
		Features: wfcore.CapSecrets, ABI: wfcore.PluginABI,
		Permissions: wfcore.Permissions{Secrets: true},
	}
}

func (p *credentialPlugin) Init(cx *wfcore.PluginCtx) error {
	settings, err := LoadSettingsContext(cx.Context())
	if err != nil {
		return err
	}
	store, err := OpenFileStoreWith(Options{
		Path: settings.Path, Strict: settings.Strict, EnvFallback: settings.EnvFallback,
	})
	if err != nil {
		return err
	}
	// Telemetry carries only the ref and presence; the value never leaves the
	// store (0505 AC-02).
	if bus, ok := wfcore.Get[*wfcore.EventBus](cx); ok {
		store.Observer = func(ev wfcore.CapabilityEvent) { bus.PublishCapability(ev) }
	}
	store.Bind(cx)
	// Expose the interface value, never the concrete type, to providers.
	wfcore.Provide[wfcore.CredentialStore](cx, store)
	return nil
}

func (p *credentialPlugin) Shutdown() {}
