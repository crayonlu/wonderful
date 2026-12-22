package wfpolicy

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Risk classifies a remote source. High-risk sources may not touch policy.
type Risk string

const (
	RiskLow  Risk = "low"
	RiskHigh Risk = "high"
)

// RemoteRecord is one applied remote source, kept for the session header.
type RemoteRecord struct {
	Label string   `json:"label"`
	Risk  Risk     `json:"risk"`
	Keys  []string `json:"keys"`
}

// RemoteSource is a control-plane settings payload.
type RemoteSource struct {
	Label string
	Risk  Risk
	Table map[string]any
}

// Policy is the frozen result of the pre-graph policy stage.
type Policy struct {
	Config *wfconfig.Config
	Req    Requirements

	locks     map[string]bool
	resources []string
	trusted   bool
	remote    []RemoteRecord

	// Observer receives one ConfigSource event per applied source. It lets a
	// runner publish the provenance without this package depending on the bus.
	Observer func(wfcore.CapabilityEvent)
}

// Options extends the config options with the trust decision.
type Options struct {
	Config wfconfig.Options
	// TrustedForce mirrors --trust-project for a headless caller.
	TrustedForce bool
}

// Load reads the layers, enforces the lock set and freezes the result.
func Load(opts Options) (*Policy, error) {
	co := opts.Config
	// An explicit WF_CONFIG is the user layer: it replaces the default user file
	// so `wf run` keeps one obvious source while project/managed still layer on
	// top of it.
	if p := co.Env["WF_CONFIG"]; p != "" {
		co.UserFile = p
	}
	// --trust-project is the caller's decision for this run; it must also read
	// the project layer, not just lift the write gate.
	if opts.TrustedForce {
		co.TrustProject = true
	}
	views, err := wfconfig.Layers(co)
	if err != nil {
		return nil, err
	}
	req := Requirements{Values: map[string]any{}}
	for _, v := range views {
		if v.Layer != wfconfig.LayerManaged {
			continue
		}
		raw, ok := v.Table["requirements"]
		if !ok {
			continue
		}
		table, ok := raw.(map[string]any)
		if !ok {
			return nil, policyErr(wfcore.WF6500, "requirements", "a table")
		}
		parsed, err := parseRequirements(table)
		if err != nil {
			return nil, err
		}
		req = mergeRequirements(req, parsed)
	}
	if err := req.validate(); err != nil {
		return nil, err
	}

	co.Locked = req.Locks
	cfg, err := wfconfig.Load(co)
	if err != nil {
		return nil, err
	}
	if err := wfconfig.Validate(cfg); err != nil {
		return nil, err
	}
	locks := map[string]bool{}
	for _, key := range req.Locks {
		locks[key] = true
		// Any write from a lower layer is a violation, even with the same value:
		// a lock means "only the admin sets this".
		if prov, ok := cfg.Provenance[key]; ok {
			if prov.Source != wfconfig.LayerManaged || prov.OverriddenBy != "" {
				return nil, lockErr(key, prov.Source, prov.OverriddenBy)
			}
		}
	}
	forced := map[string]any{}
	for key, val := range req.Values {
		wfconfig.SetPath(forced, key, val)
	}
	if len(forced) > 0 {
		wfconfig.ApplyLayer(cfg, forced, wfconfig.LayerManaged, "requirements")
	}
	for _, key := range req.Locks {
		if prov := cfg.Provenance[key]; prov.Source != wfconfig.LayerManaged {
			return nil, lockErr(key, prov.Source, prov.OverriddenBy)
		}
	}

	p := &Policy{Config: cfg, Req: req, locks: locks}
	p.resources = projectResources(co.Cwd)
	p.trusted = opts.TrustedForce || co.TrustProject || len(p.resources) == 0
	return p, nil
}

// Locked reports whether the managed layer owns key.
func (p *Policy) Locked(key string) bool { return p.locks[key] }

// LockList returns the locked keys in sorted order.
func (p *Policy) LockList() []string {
	out := make([]string, 0, len(p.locks))
	for k := range p.locks {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// InForce returns the effective value for a dotted key.
func (p *Policy) InForce(key string) (any, bool) { return wfconfig.GetPath(p.Config.Table, key) }

// ProjectTrusted reports whether project resources may be used.
func (p *Policy) ProjectTrusted() bool { return p.trusted }

// ProjectResources lists the project-owned paths that need trust.
func (p *Policy) ProjectResources() []string { return append([]string(nil), p.resources...) }

// WritesAllowed is false while untrusted project resources exist: the run keeps
// working with read-only tools (AC-02).
func (p *Policy) WritesAllowed() bool { return p.trusted }

// TrustNotice returns the WF6503 hint a headless runner prints when it degrades.
func (p *Policy) TrustNotice() error {
	if p.trusted {
		return nil
	}
	return &wfcore.WFError{
		Code: wfcore.WF6503, Op: "project_untrusted",
		Msg:  "project resources are present but untrusted: " + fmt.Sprint(p.resources),
		Hint: "rerun with --trust-project (or set WF_TRUST_PROJECT=1) after reviewing them",
	}
}

// AssertProjectAccess fails when a caller demands project resources while the
// directory is untrusted.
func (p *Policy) AssertProjectAccess() error { return p.TrustNotice() }

// MergeRemote applies a control-plane source. A remote payload may never write a
// locked key, and its risk is recorded either way.
func (p *Policy) MergeRemote(src RemoteSource) error {
	if src.Label == "" || (src.Risk != RiskLow && src.Risk != RiskHigh) {
		return policyErr(wfcore.WF6500, "remote."+src.Label, "a label and risk low|high")
	}
	keys := leafKeys(src.Table, "")
	for _, key := range keys {
		if p.locks[key] {
			p.recordRemote(src, keys)
			return &wfcore.WFError{
				Code: wfcore.WF6501, Op: "remote_locked_key",
				Msg:  "remote source " + src.Label + " tried to write locked key " + key,
				Hint: "policy keys are admin-owned; remove it from the remote payload",
			}
		}
	}
	wfconfig.ApplyLayer(p.Config, src.Table, wfconfig.LayerRemote, "remote:"+src.Label)
	p.recordRemote(src, keys)
	return nil
}

func (p *Policy) recordRemote(src RemoteSource, keys []string) {
	p.remote = append(p.remote, RemoteRecord{Label: src.Label, Risk: src.Risk, Keys: keys})
	if p.Observer != nil {
		p.Observer(wfcore.ConfigSource{Kind: "remote", Label: src.Label, Risk: string(src.Risk)})
	}
}

// Remote returns the applied remote sources.
func (p *Policy) Remote() []RemoteRecord { return append([]RemoteRecord(nil), p.remote...) }

// Provenance is the leaf source map, for the session header and `wf policy`.
func (p *Policy) Provenance() map[string]wfconfig.Provenance { return p.Config.Provenance }

// WriteEffective writes the merged configuration to a 0600 temp file so every
// plugin reads the same four-layer result instead of the raw WF_CONFIG file.
func (p *Policy) WriteEffective() (string, func(), error) {
	// The requirements block is policy metadata, not plugin configuration.
	table := make(map[string]any, len(p.Config.Table))
	for k, v := range p.Config.Table {
		if k == "requirements" {
			continue
		}
		table[k] = v
	}
	body, err := toml.Marshal(table)
	if err != nil {
		return "", nil, &wfcore.WFError{Code: wfcore.WF6502, Op: "policy_effective",
			Msg: "marshal effective config: " + err.Error()}
	}
	f, err := os.CreateTemp("", "wf-effective-*.toml")
	if err != nil {
		return "", nil, &wfcore.WFError{Code: wfcore.WF6502, Op: "policy_effective",
			Msg: "create effective config: " + err.Error()}
	}
	name := f.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, &wfcore.WFError{Code: wfcore.WF6502, Op: "policy_effective", Msg: err.Error()}
	}
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, &wfcore.WFError{Code: wfcore.WF6502, Op: "policy_effective", Msg: err.Error()}
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, &wfcore.WFError{Code: wfcore.WF6502, Op: "policy_effective", Msg: err.Error()}
	}
	return name, cleanup, nil
}

// Summary is the audit record written into the session header.
type Summary struct {
	Sources        []string          `json:"sources"`
	Locks          []string          `json:"locks"`
	ProjectTrusted bool              `json:"project_trusted"`
	ProjectFiles   []string          `json:"project_files,omitempty"`
	Remote         []RemoteRecord    `json:"remote,omitempty"`
	Provenance     map[string]string `json:"provenance,omitempty"`
}

// Auditable returns the frozen summary. Provenance is reduced to layer names so
// the record stays small and stable across machines.
func (p *Policy) Auditable() Summary {
	sum := Summary{
		Sources: p.Config.Sources, Locks: p.LockList(),
		ProjectTrusted: p.trusted, ProjectFiles: p.resources, Remote: p.remote,
		Provenance: map[string]string{},
	}
	for k, v := range p.Config.Provenance {
		// requirements.* is the policy document itself, not a configuration key
		// a run consumed.
		if strings.HasPrefix(k, "requirements.") {
			continue
		}
		sum.Provenance[k] = string(v.Source)
	}
	sort.Strings(sum.Locks)
	return sum
}

// projectResources lists project-owned paths. Instruction files are documents,
// not executable resources, so they are not part of this set.
func projectResources(cwd string) []string {
	if cwd == "" {
		return nil
	}
	var out []string
	for _, rel := range []string{".wf/config.toml", ".wf/hooks", ".wf/skills"} {
		path := filepath.Join(cwd, rel)
		if _, err := os.Stat(path); err == nil {
			out = append(out, path)
		}
	}
	return out
}

func leafKeys(table map[string]any, prefix string) []string {
	var out []string
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		full := k
		if prefix != "" {
			full = prefix + "." + k
		}
		if m, ok := table[k].(map[string]any); ok {
			out = append(out, leafKeys(m, full)...)
			continue
		}
		out = append(out, full)
	}
	return out
}

func policyErr(code wfcore.WFCode, path, want string) error {
	return &wfcore.WFError{Code: code, Op: "policy_requirements",
		Msg:  path + " must be " + want,
		Hint: "see issues/0602-core-policy.md for the requirements schema"}
}

func lockErr(key string, source, overriddenBy wfconfig.Layer) error {
	hint := "set it only in requirements.toml; a lock cannot be written by env, user or project"
	if overriddenBy != "" {
		hint = "remove it from the " + string(overriddenBy) + " layer; managed owns " + key
	}
	return &wfcore.WFError{Code: wfcore.WF6501, Op: "policy_locked_key",
		Msg: "locked key " + key + " was set by the " + string(source) + " layer", Hint: hint}
}
