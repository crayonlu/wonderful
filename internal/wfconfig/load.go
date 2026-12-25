package wfconfig

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type source struct {
	layer  Layer
	path   string
	table  map[string]any
	interp bool
}

// LayerView is one raw configuration layer with its source path.
type LayerView struct {
	Layer Layer
	Path  string
	Table map[string]any
}

// Layers reads every layer in merge order (env, user, project, managed) and
// interpolates the non-managed ones. Load builds on it, and policy checks read
// the managed table directly instead of the merge.
func Layers(opts Options) ([]LayerView, error) {
	var layers []source
	if p := opts.Env["WF_PRESET"]; p != "" {
		layers = append(layers, source{layer: LayerEnv, table: map[string]any{
			"plugins": map[string]any{"preset": p},
		}, interp: false})
	}
	if opts.UserFile != "" {
		t, ok, err := readTOML(opts.UserFile, true)
		if err != nil {
			return nil, err
		}
		if ok {
			layers = append(layers, source{LayerUser, opts.UserFile, t, true})
		}
	}
	if opts.TrustProject && opts.ProjectFile != "" {
		t, ok, err := readTOML(opts.ProjectFile, true)
		if err != nil {
			return nil, err
		}
		if ok {
			layers = append(layers, source{LayerProject, opts.ProjectFile, t, true})
		}
	}
	if !opts.SkipManaged {
		for _, path := range opts.ManagedFiles {
			// Managed files are usually absent; a present but unreadable or
			// malformed one still fails closed.
			t, ok, err := readTOML(path, true)
			if err != nil {
				return nil, err
			}
			if ok {
				layers = append(layers, source{LayerManaged, path, t, false})
			}
		}
	}
	out := make([]LayerView, 0, len(layers))
	for _, l := range layers {
		if l.interp {
			if err := interpolate(l.table, opts.Env); err != nil {
				return nil, err
			}
		}
		out = append(out, LayerView{Layer: l.layer, Path: l.path, Table: l.table})
	}
	return out, nil
}

// Load reads and merges the four layers. managed always wins; pin conflicts in
// lower layers are WF1011 instead of being silently ignored.
func Load(opts Options) (*Config, error) {
	views, err := Layers(opts)
	if err != nil {
		return nil, err
	}
	pins := map[string]any{}
	for _, v := range views {
		if v.Layer == LayerManaged {
			collectPins(v.Table, "", pins)
		}
	}
	// A locked key is the policy layer's business: it reports WF6501 for any
	// lower-layer write, so the generic pin check must not pre-empt it.
	for _, key := range opts.Locked {
		delete(pins, key)
	}
	cfg := &Config{Table: map[string]any{}, Provenance: map[string]Provenance{}}
	for k := range pins {
		cfg.Pins = append(cfg.Pins, k)
	}
	sort.Strings(cfg.Pins)
	for _, v := range views {
		if v.Layer != LayerManaged {
			if err := checkPins(source{v.Layer, v.Path, v.Table, false}, pins); err != nil {
				return nil, err
			}
		}
		merge(cfg, v.Table, v.Layer, v.Path, "")
		cfg.Sources = append(cfg.Sources, v.Path)
	}
	if p, ok := leaf(cfg.Table, "plugins.preset").(string); ok {
		cfg.Preset = p
	}
	return cfg, nil
}

// ApplyLayer merges one extra table into cfg at the given layer rank. Policy
// uses it to inject managed forced values after the file layers.
func ApplyLayer(cfg *Config, table map[string]any, layer Layer, label string) {
	merge(cfg, table, layer, label, "")
}

// SetPath writes a value at a dotted key.
func SetPath(table map[string]any, dotted string, v any) { set(table, dotted, v) }

// GetPath reads a dotted key.
func GetPath(table map[string]any, dotted string) (any, bool) { return getPath(table, dotted) }

func readTOML(path string, optional bool) (map[string]any, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) && optional {
			return nil, false, nil
		}
		return nil, false, cfgErr("WF1009", path, "readable TOML file", "check permissions", "")
	}
	var t map[string]any
	if err := toml.Unmarshal(b, &t); err != nil {
		// Never echo the parser message: it can contain the offending line.
		return nil, false, cfgErr("WF1009", path, "valid TOML", "run wf config validate for the key path", "")
	}
	return t, true, nil
}

// merge deep-merges src into cfg.Table and records leaf provenance.
func merge(cfg *Config, src map[string]any, layer Layer, path, prefix string) {
	keys := make([]string, 0, len(src))
	for k := range src {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		full := k
		if prefix != "" {
			full = prefix + "." + k
		}
		v := src[k]
		if m, ok := v.(map[string]any); ok {
			dst, _ := leaf(cfg.Table, full).(map[string]any)
			if dst == nil {
				dst = map[string]any{}
				set(cfg.Table, full, dst)
			}
			merge(cfg, m, layer, path, full)
			continue
		}
		prev := cfg.Provenance[full]
		set(cfg.Table, full, v)
		p := Provenance{Source: layer, Path: path}
		if prev.Source != "" && prev.Source != layer {
			p.OverriddenBy = prev.Source
		}
		cfg.Provenance[full] = p
	}
}

func leaf(table map[string]any, dotted string) any {
	parts := strings.Split(dotted, ".")
	var cur any = table
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = m[p]
		if !ok {
			return nil
		}
	}
	return cur
}

func set(table map[string]any, dotted string, v any) {
	parts := strings.Split(dotted, ".")
	cur := table
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = v
}

func collectPins(t map[string]any, prefix string, out map[string]any) {
	for k, v := range t {
		full := k
		if prefix != "" {
			full = prefix + "." + k
		}
		if m, ok := v.(map[string]any); ok {
			collectPins(m, full, out)
			continue
		}
		if isPinPath(full) {
			out[full] = v
		}
	}
}

// isPinPath marks admin-owned keys: policy plus sandbox/approval options.
func isPinPath(path string) bool {
	return strings.HasPrefix(path, "policy.") ||
		strings.HasPrefix(path, "plugins.options.sandbox.") ||
		strings.HasPrefix(path, "plugins.options.approval.")
}

func checkPins(l source, pins map[string]any) error {
	for path, want := range pins {
		if got, ok := getPath(l.table, path); ok && !reflect.DeepEqual(got, want) {
			return cfgErr("WF1011", path, fmt.Sprintf("%v (managed)", want),
				"managed pins cannot be overridden; remove the "+string(l.layer)+" value", l.layer)
		}
	}
	return nil
}

func getPath(t map[string]any, dotted string) (any, bool) {
	var cur any = t
	for _, p := range strings.Split(dotted, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

var interpRE = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// interpolate resolves ${VAR} and $VAR ($$ escapes) in user/project/env layers.
func interpolate(v any, env map[string]string) error {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			switch c := child.(type) {
			case map[string]any, []any:
				if err := interpolate(c, env); err != nil {
					return err
				}
			case string:
				got, err := interpString(c, env, k)
				if err != nil {
					return err
				}
				x[k] = got
			}
		}
	case []any:
		for i, child := range x {
			if s, ok := child.(string); ok {
				got, err := interpString(s, env, "")
				if err != nil {
					return err
				}
				x[i] = got
			}
		}
	}
	return nil
}

func interpString(s string, env map[string]string, path string) (string, error) {
	var missing string
	out := interpRE.ReplaceAllStringFunc(s, func(m string) string {
		if m == "$$" {
			return "$"
		}
		var name string
		if strings.HasPrefix(m, "${") {
			name = strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}")
		} else {
			name = strings.TrimPrefix(m, "$")
		}
		if v, ok := env[name]; ok {
			return v
		}
		missing = name
		return m
	})
	if missing != "" {
		return "", cfgErr("WF1009", path, "defined environment variable "+missing, "set "+missing+" or remove the interpolation", "")
	}
	return out, nil
}

var _ = wfcore.WF1008

// Lookup resolves a dotted key in the effective table.
func Lookup(cfg *Config, dotted string) (any, bool) {
	if cfg == nil {
		return nil, false
	}
	return getPath(cfg.Table, dotted)
}

// PluginOptions returns one plugin's options table from a config file. It
// accepts both the literal-key form ("[plugins.options.\"core.telemetry\"]")
// and the nested-table form ("[plugins.options.core.telemetry]"): the policy
// stage's effective TOML emits the nested form, so loaders that read the file
// themselves must accept both or they silently lose their section.
func PluginOptions(path, id string) (map[string]any, bool) {
	if path == "" {
		return nil, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var doc map[string]any
	if err := toml.Unmarshal(b, &doc); err != nil {
		return nil, false
	}
	return PluginOptionsFromTable(doc, id)
}

// PluginOptionsFromTable is PluginOptions over an already-parsed document.
func PluginOptionsFromTable(doc map[string]any, id string) (map[string]any, bool) {
	plugins, _ := doc["plugins"].(map[string]any)
	options, _ := plugins["options"].(map[string]any)
	if options == nil {
		return nil, false
	}
	if sec, ok := options[id].(map[string]any); ok {
		return sec, true
	}
	var cur any = options
	for _, part := range strings.Split(id, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	sec, ok := cur.(map[string]any)
	return sec, ok
}
