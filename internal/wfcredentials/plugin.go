package wfcredentials

import (
	"os"
	"path/filepath"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in credentials plugin id.
const PluginID wfcore.PluginID = "credentials.file"

type credentialPlugin struct{}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{
				ID: PluginID, Version: "0.0.0", Kind: wfcore.KindCredentialStore,
				Features: wfcore.CapSecrets, ABI: wfcore.PluginABI,
			}
		},
		New: func() wfcore.Plugin { return &credentialPlugin{} },
	})
}

func (p *credentialPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindCredentialStore,
		Features: wfcore.CapSecrets, ABI: wfcore.PluginABI,
	}
}

func (p *credentialPlugin) Init(cx *wfcore.PluginCtx) error {
	path := os.Getenv("WF_CREDENTIALS_PATH")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		path = filepath.Join(home, ".wf", "credentials", "credentials.toml")
	}
	store, err := OpenFileStore(path)
	if err != nil {
		return err
	}
	// Expose the interface value, never the concrete type, to providers.
	wfcore.Provide[wfcore.CredentialStore](cx, store)
	return nil
}

func (p *credentialPlugin) Shutdown() {}
