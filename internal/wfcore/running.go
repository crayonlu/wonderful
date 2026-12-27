package wfcore

import (
	"context"
	"fmt"
)

// Running is a fully initialised plugin graph. It is immutable after creation;
// Shutdown is the only mutation and it is idempotent.
type Running struct {
	graph     *ResolvedGraph
	instances []Plugin
	ctxs      map[PluginID]*PluginCtx
	shutdown  bool
}

// Instantiate creates every enabled plugin in topo order and calls Init serially.
// Any failure rolls back all already-initialised plugins in reverse order and
// returns WF1006. A panic inside Init is caught and reported as WF1006.
func (g *ResolvedGraph) Instantiate() (*Running, error) {
	return g.InstantiateContext(context.Background())
}

// InstantiateContext creates every plugin with the per-session Scope carried
// by ctx available through PluginCtx.Context() (issue 0806).
func (g *ResolvedGraph) InstantiateContext(ctx context.Context) (*Running, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	r := &Running{graph: g, ctxs: map[PluginID]*PluginCtx{}}
	shared := newServiceRegistry()
	for _, id := range g.order {
		meta := g.metas[id]
		reg := g.regs[id]

		inst, err := newPlugin(reg)
		if err != nil {
			r.rollback()
			return nil, errPluginInitFailed(id, err)
		}
		cx := newPluginCtx(meta, shared, ctx)
		if err := safeInit(inst, cx); err != nil {
			r.rollback()
			return nil, errPluginInitFailed(id, err)
		}
		r.instances = append(r.instances, inst)
		r.ctxs[id] = cx
	}
	return r, nil
}

func newPlugin(reg PluginRegistration) (p Plugin, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic in plugin constructor: %v", r)
		}
	}()
	return reg.New(), nil
}

func safeInit(p Plugin, cx *PluginCtx) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic in Init: %v", r)
		}
	}()
	return p.Init(cx)
}

// rollback shuts down already-initialised instances in reverse init order.
// The failing plugin is not in r.instances, so its Shutdown is never called.
func (r *Running) rollback() {
	for i := len(r.instances) - 1; i >= 0; i-- {
		safeShutdown(r.instances[i])
	}
	r.instances = nil
}

func safeShutdown(p Plugin) {
	defer func() { _ = recover() }()
	p.Shutdown()
}

// Shutdown shuts every instance down in reverse init order (idempotent).
func (r *Running) Shutdown() {
	if r.shutdown {
		return
	}
	r.shutdown = true
	for i := len(r.instances) - 1; i >= 0; i-- {
		safeShutdown(r.instances[i])
	}
}

// Ctx returns the PluginCtx of an initialised plugin (nil if not in the graph).
func (r *Running) Ctx(id PluginID) *PluginCtx { return r.ctxs[id] }
