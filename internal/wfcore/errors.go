package wfcore

import (
	"errors"
	"fmt"
	"strings"
)

// WFCode is a stable wonderful error code. Codes in WF1xxx are kernel/config.
type WFCode string

const (
	WF1001 WFCode = "WF1001" // unknown plugin id
	WF1002 WFCode = "WF1002" // missing dependency
	WF1003 WFCode = "WF1003" // capability conflict
	WF1004 WFCode = "WF1004" // dependency cycle
	WF1005 WFCode = "WF1005" // unavailable plugin / ABI mismatch
	WF1006 WFCode = "WF1006" // plugin init failed
	WF1007 WFCode = "WF1007" // capability denied

	WF4001 WFCode = "WF4001" // message: unpaired tool call
	WF4002 WFCode = "WF4002" // message: duplicate/orphan tool result id
	WF4003 WFCode = "WF4003" // message: system prefix bytes drift
	WF4004 WFCode = "WF4004" // message: stale generation delta

	WF7001 WFCode = "WF7001" // session replay cannot reproduce the recorded plugin graph
)

// WFError is a typed, actionable error with a stable code. Message text is for humans;
// Code is for machines. Hint carries the suggested fix (never parsed by callers).
type WFError struct {
	Code  WFCode
	Op    string // short machine operation, e.g. "unknown_plugin"
	Msg   string
	Hint  string
	Cycle []PluginID
}

func (e *WFError) Error() string {
	if e == nil {
		return ""
	}
	s := fmt.Sprintf("%s %s: %s", e.Code, e.Op, e.Msg)
	if e.Hint != "" {
		s += " (hint: " + e.Hint + ")"
	}
	return s
}

// CodeOf returns the WF error code of err, or "" when it carries none.
func CodeOf(err error) WFCode {
	var wf *WFError
	if errors.As(err, &wf) {
		return wf.Code
	}
	return ""
}

func newWFErr(code WFCode, op, msg, hint string) *WFError {
	return &WFError{Code: code, Op: op, Msg: msg, Hint: hint}
}

func errUnknownPlugin(id PluginID, suggestion string) *WFError {
	s := fmt.Sprintf("plugin %q is not in the compiled registry (unknown_plugin)", id)
	hint := "run `wf plugins list` to see compiled plugin ids"
	if suggestion != "" {
		hint = fmt.Sprintf("did you mean %q? run `wf plugins list`", suggestion)
	}
	return newWFErr(WF1001, "unknown_plugin", s, hint)
}

func errMissingDependency(id, requires PluginID) *WFError {
	msg := fmt.Sprintf("plugin %q requires plugin %q which is not enabled", id, requires)
	return newWFErr(WF1002, "missing_dependency", msg,
		fmt.Sprintf("add %q to [plugins].enable, or disable %q", requires, id))
}

func errDependencyCycle(cycle []PluginID) *WFError {
	ids := make([]string, len(cycle))
	for i, id := range cycle {
		ids[i] = string(id)
	}
	e := newWFErr(WF1004, "dependency_cycle",
		"dependency cycle: "+strings.Join(ids, " -> "), "break the cycle among the listed plugin ids")
	e.Cycle = append([]PluginID(nil), cycle...)
	return e
}

func errUnavailablePlugin(id PluginID, reason string) *WFError {
	return newWFErr(WF1005, "unavailable_plugin",
		fmt.Sprintf("plugin %q is known but not available in this build: %s", id, reason),
		"rebuild with the plugin's build tag or remove it from [plugins].enable")
}

func errABIMismatch(id PluginID, got, want uint32) *WFError {
	return newWFErr(WF1005, "plugin_abi_mismatch",
		fmt.Sprintf("plugin %q has ABI %d, want %d", id, got, want),
		"this plugin was built against a different plugin ABI")
}

func errPluginInitFailed(id PluginID, cause interface{}) *WFError {
	return newWFErr(WF1006, "plugin_init_failed",
		fmt.Sprintf("plugin %q failed to initialise: %v", id, cause),
		"fix the plugin's config or disable it; initialised plugins were rolled back")
}

func errCapabilityDenied(id PluginID, feature string) *WFError {
	return newWFErr(WF1007, "capability_denied",
		fmt.Sprintf("plugin %q called %s without declaring the capability", id, feature),
		"add the capability to PluginMeta.Features")
}
