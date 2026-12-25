package wfconfig

import (
	"fmt"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

var topLevelKeys = map[string]bool{"plugins": true, "policy": true, "redact": true, "requirements": true, "hooks": true, "mcp": true, "approval": true, "sandbox": true}

var pluginKeys = map[string]bool{"preset": true, "enable": true, "disable": true, "options": true, "trusted": true}

// Validate rejects unknown keys, unknown presets and unknown plugin ids.
func Validate(cfg *Config) error {
	if cfg == nil {
		return cfgErr("WF1009", "<config>", "a loaded config", "", "")
	}
	for _, k := range sortedKeys(cfg.Table) {
		if !topLevelKeys[k] {
			return cfgErr("WF1008", k, "one of plugins, policy, redact, requirements, hooks, mcp, approval, sandbox", suggest(k, keys(topLevelKeys)), "")
		}
	}
	plugins, _ := cfg.Table["plugins"].(map[string]any)
	for _, k := range sortedKeys(plugins) {
		if !pluginKeys[k] {
			return cfgErr("WF1008", "plugins."+k, "preset, enable, disable, trusted or options",
				suggest(k, keys(pluginKeys)), "")
		}
	}
	if p, ok := plugins["preset"]; ok {
		name, isStr := p.(string)
		if !isStr {
			return cfgErr("WF1009", "plugins.preset", "string", "", "")
		}
		known := false
		for _, n := range wfcore.PresetNames() {
			if n == name {
				known = true
			}
		}
		if !known {
			return cfgErr("WF1012", "plugins.preset", "one of "+strings.Join(wfcore.PresetNames(), ", "),
				"unknown preset "+name, "")
		}
	}
	registered := map[string]bool{}
	for _, m := range wfcore.RegisteredMeta() {
		registered[string(m.ID)] = true
	}
	// trusted names external plugin ids (for example "mcp.github"), which are
	// not registered plugins, so only the shape is validated here.
	if raw, ok := plugins["trusted"]; ok {
		list, isList := raw.([]any)
		if !isList {
			return cfgErr("WF1009", "plugins.trusted", "array of plugin ids", "", "")
		}
		for i, item := range list {
			if _, isStr := item.(string); !isStr {
				return cfgErr("WF1009", fmt.Sprintf("plugins.trusted[%d]", i), "string", "", "")
			}
		}
	}
	for _, key := range []string{"enable", "disable"} {
		raw, ok := plugins[key]
		if !ok {
			continue
		}
		list, isList := raw.([]any)
		if !isList {
			return cfgErr("WF1009", "plugins."+key, "array of plugin ids", "", "")
		}
		for i, item := range list {
			id, isStr := item.(string)
			if !isStr {
				return cfgErr("WF1009", fmt.Sprintf("plugins.%s[%d]", key, i), "string", "", "")
			}
			if !registered[id] {
				return cfgErr("WF1008", fmt.Sprintf("plugins.%s[%d]", key, i),
					"a built-in plugin id", suggest(id, keys(registered)), "")
			}
		}
	}
	options, _ := plugins["options"].(map[string]any)
	for _, pid := range sortedKeys(options) {
		if registered[pid] {
			continue
		}
		prefix := pid + "."
		namespace := false
		for id := range registered {
			if strings.HasPrefix(id, prefix) {
				namespace = true
				break
			}
		}
		if !namespace {
			return cfgErr("WF1008", "plugins.options."+pid, "a built-in plugin id",
				suggest(pid, keys(registered)), "")
		}
	}
	return validateOptions(options)
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func keys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// suggest returns the nearest candidate within a small edit distance.
func suggest(target string, candidates []string) string {
	best, bestD := "", 1<<30
	for _, c := range candidates {
		d := levenshtein(target, c)
		if d < bestD {
			best, bestD = c, d
		}
	}
	if bestD <= len(target)/2+2 {
		return "did you mean " + best + "?"
	}
	return ""
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = minInt(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

func minInt(xs ...int) int {
	m := xs[0]
	for _, x := range xs[1:] {
		if x < m {
			m = x
		}
	}
	return m
}
