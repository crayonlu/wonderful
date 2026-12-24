package wfcontrol

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in control interface plugin id.
const PluginID wfcore.PluginID = "core.control"

// Dispatcher is a callable bound to a ControlCtx. Surfaces (CLI, SDK, ACP) hold
// one of these instead of re-implementing any semantics.
type Dispatcher func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error)

type controlPlugin struct{}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&controlPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &controlPlugin{} },
	})
}

func (p *controlPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindControlInterface,
		ABI: wfcore.PluginABI,
	}
}

func (p *controlPlugin) Init(cx *wfcore.PluginCtx) error {
	base := &ControlCtx{Surface: SurfaceSDK, Caps: wfcore.CapFSWrite | wfcore.CapNetEgress | wfcore.CapProcSpawn}
	// The session seam is optional here: a CLI caller builds a richer context.
	wfcore.Provide[[]OpSpec](cx, Ops())
	wfcore.Provide[Dispatcher](cx, func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
		return Dispatch(ctx, op, args, base)
	})
	return nil
}

func (p *controlPlugin) Shutdown() {}
