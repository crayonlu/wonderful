// Package wfpolicy implements core.policy (issue 0602): the managed layer owns
// a lock set that no other layer may write, project resources need trust, and a
// remote source must declare its risk. It runs before the plugin graph is built,
// because the merged configuration decides which plugins exist.
package wfpolicy

import (
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Requirements is the managed-layer policy document. Keys are dotted config
// paths, so there is no underscore-to-dot guessing:
//
//	[requirements]
//	plugin_abi = 1
//	lock = ["plugins.options.approval.mode"]
//	[requirements.values]
//	"plugins.options.approval.mode" = "ask"
type Requirements struct {
	ABIVersion int
	Locks      []string
	Values     map[string]any
}

// RequirementsABI is the only supported requirements schema.
const RequirementsABI = 1

func parseRequirements(raw map[string]any) (Requirements, error) {
	r := Requirements{Values: map[string]any{}}
	for k, v := range raw {
		switch k {
		case "plugin_abi":
			n, ok := v.(int64)
			if !ok {
				return r, policyErr(wfcore.WF6500, "requirements.plugin_abi", "an integer")
			}
			r.ABIVersion = int(n)
		case "lock":
			list, ok := v.([]any)
			if !ok {
				return r, policyErr(wfcore.WF6500, "requirements.lock", "an array of dotted config keys")
			}
			for _, item := range list {
				s, ok := item.(string)
				if !ok || !validKey(s) {
					return r, policyErr(wfcore.WF6500, "requirements.lock", "dotted config keys such as plugins.options.approval.mode")
				}
				r.Locks = append(r.Locks, s)
			}
		case "values":
			table, ok := v.(map[string]any)
			if !ok {
				return r, policyErr(wfcore.WF6500, "requirements.values", "a table of dotted config keys")
			}
			for key, val := range table {
				if !validKey(key) {
					return r, policyErr(wfcore.WF6500, "requirements.values."+key, "a dotted config key")
				}
				r.Values[key] = val
			}
		default:
			return r, policyErr(wfcore.WF6500, "requirements."+k,
				"plugin_abi, lock or values")
		}
	}
	return r, nil
}

// mergeRequirements lets a later managed file extend the earlier one.
func mergeRequirements(into, from Requirements) Requirements {
	if from.ABIVersion != 0 {
		into.ABIVersion = from.ABIVersion
	}
	seen := map[string]bool{}
	for _, k := range into.Locks {
		seen[k] = true
	}
	for _, k := range from.Locks {
		if !seen[k] {
			into.Locks = append(into.Locks, k)
			seen[k] = true
		}
	}
	for k, v := range from.Values {
		into.Values[k] = v
	}
	return into
}

func (r *Requirements) validate() error {
	if r.ABIVersion != 0 && r.ABIVersion != RequirementsABI {
		return policyErr(wfcore.WF6500, "requirements.plugin_abi",
			"1 (this build speaks requirements abi 1)")
	}
	for _, key := range r.Locks {
		if _, ok := r.Values[key]; !ok {
			return policyErr(wfcore.WF6500, "requirements.values."+key,
				"a managed value for every locked key")
		}
	}
	return nil
}

// validKey rejects empty paths and path segments that would make a lock
// ambiguous (trailing dots, empty segments, whitespace).
func validKey(key string) bool {
	if key == "" || strings.ContainsAny(key, " \t\n") {
		return false
	}
	for _, part := range strings.Split(key, ".") {
		if part == "" {
			return false
		}
	}
	return true
}
