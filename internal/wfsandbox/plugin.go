package wfsandbox

import (
	"os"
	"os/exec"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in sandbox plugin.
const PluginID wfcore.PluginID = "sandbox.default"

type sandboxPlugin struct {
	opts     Options
	backend  wfcore.BackendName
	fail     bool
	confine  func(*exec.Cmd, wfcore.SandboxPolicy) error
	observer func(wfcore.CapabilityEvent)
	forceErr error
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&sandboxPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &sandboxPlugin{} },
	})
}

func (p *sandboxPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindSandbox,
		Requires: []wfcore.PluginID{"tool.shell"}, ABI: wfcore.PluginABI,
	}
}

func (p *sandboxPlugin) Backend() wfcore.BackendName { return p.backend }

// Init validates the policy and refuses to start when a profile needs a backend
// this host does not have (fail closed, WF6102).
func (p *sandboxPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	approvalMode, err := approvalMode(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	if err := ValidateProfile(cfg, approvalMode); err != nil {
		return err
	}
	p.fail = cfg.FailIfUnavailable
	p.backend = backend()
	p.confine = confine
	p.observer = nil
	if bus, ok := wfcore.Get[*wfcore.EventBus](cx); ok {
		p.observer = func(ev wfcore.CapabilityEvent) { bus.PublishCapability(ev) }
	}
	ws := wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if ws == "" {
		ws, _ = os.Getwd()
	}
	p.opts = Options{
		Profile:       wfcore.SandboxProfile(cfg.Profile),
		WritableRoots: cfg.WritableRoots,
		NetAllow:      cfg.NetAllow,
		NetDenyAll:    cfg.NetDenyAllElse,
		Workspace:     ws,
	}
	if len(p.opts.WritableRoots) == 0 {
		p.opts.WritableRoots = []string{ws}
	}
	if err := available(); err != nil {
		p.backend = wfcore.BackendNone
		if p.fail {
			return err
		}
	}
	wfcore.Provide[wfcore.Sandbox](cx, p)
	if setter, ok := wfcore.Get[wfcore.SandboxSetter](cx); ok {
		setter.SetSandbox(p)
	}
	return nil
}

func (p *sandboxPlugin) Shutdown() {}

// PolicyFor derives the policy for a capability mask.
func (p *sandboxPlugin) PolicyFor(caps wfcore.CapabilityMask) (wfcore.SandboxPolicy, error) {
	return p.opts.PolicyFor(caps)
}

// Confine rewrites cmd to run inside the policy. A failure emits SandboxDenied
// and returns an error; the caller must never fall back to running cmd directly.
func (p *sandboxPlugin) Confine(cmd *exec.Cmd, pol wfcore.SandboxPolicy) error {
	if pol.Profile == wfcore.ProfileOff || pol.Profile == wfcore.ProfileDangerFull {
		return nil
	}
	if p.forceErr != nil {
		p.emit(wfcore.SandboxDenied{Backend: string(p.backend), Profile: string(pol.Profile), Reason: p.forceErr.Error()})
		return p.forceErr
	}
	if p.backend == wfcore.BackendNone {
		p.emit(wfcore.SandboxDenied{Backend: string(p.backend), Profile: string(pol.Profile),
			Reason: "no confinement backend on this host"})
		return &wfcore.WFError{Code: wfcore.WF6102, Op: "sandbox_backend",
			Msg: "sandbox is required by profile " + string(pol.Profile) + " but no backend is available"}
	}
	if err := p.confine(cmd, pol); err != nil {
		p.emit(wfcore.SandboxDenied{Backend: string(p.backend), Profile: string(pol.Profile), Reason: err.Error()})
		return err
	}
	p.emit(wfcore.SandboxApplied{Backend: string(p.backend), Profile: string(pol.Profile), Roots: pol.WritableRoots})
	return nil
}

func (p *sandboxPlugin) emit(ev wfcore.CapabilityEvent) {
	if p.observer != nil {
		p.observer(ev)
	}
}

// ValidateProfile enforces the rule that turning confinement off also requires
// yolo approval. Exported so the rule is unit-testable without a graph.
func ValidateProfile(cfg Config, approvalMode string) error {
	if cfg.Profile == string(wfcore.ProfileOff) && approvalMode != "yolo" {
		return &wfcore.WFError{Code: wfcore.WF6101, Op: "sandbox_off",
			Msg:  "sandbox.profile = off requires approval.mode = yolo",
			Hint: "set profile = workspace, or explicitly accept yolo approval"}
	}
	return nil
}

// approvalMode reads approval.mode from the config so the off/yolo rule is
// enforced at startup.
func approvalMode(path string) (string, error) {
	mode := "ask"
	if path == "" {
		return mode, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return mode, nil
		}
		return mode, err
	}
	var root map[string]any
	if err := toml.Unmarshal(b, &root); err != nil {
		return mode, nil
	}
	if ap, ok := root["approval"].(map[string]any); ok {
		if v, ok := ap["mode"].(string); ok {
			mode = v
		}
	}
	return mode, nil
}
