package wfcore

import (
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/internal/wferr"
)

// WFCode / WFError are aliases of the shared package so callers keep using wfcore.WF1001 etc.
type WFCode = wferr.WFCode
type WFError = wferr.WFError

const (
	WF1001 = wferr.WF1001
	WF1002 = wferr.WF1002
	WF1003 = wferr.WF1003
	WF1004 = wferr.WF1004
	WF1005 = wferr.WF1005
	WF1006 = wferr.WF1006
	WF1007 = wferr.WF1007
	WF1008 = wferr.WF1008
	WF1009 = wferr.WF1009
	WF1010 = wferr.WF1010
	WF1011 = wferr.WF1011
	WF1012 = wferr.WF1012
	WF1013 = wferr.WF1013

	WF4001 = wferr.WF4001
	WF4002 = wferr.WF4002
	WF4003 = wferr.WF4003
	WF4004 = wferr.WF4004

	WF4101 = wferr.WF4101
	WF4201 = wferr.WF4201
	WF4202 = wferr.WF4202
	WF4203 = wferr.WF4203
	WF4204 = wferr.WF4204
	WF4205 = wferr.WF4205
	WF4301 = wferr.WF4301
	WF4302 = wferr.WF4302
	WF4303 = wferr.WF4303
	WF4304 = wferr.WF4304
	WF4305 = wferr.WF4305
	WF4401 = wferr.WF4401
	WF4402 = wferr.WF4402
	WF4403 = wferr.WF4403
	WF4410 = wferr.WF4410
	WF4411 = wferr.WF4411
	WF4412 = wferr.WF4412
	WF4104 = wferr.WF4104
	WF4105 = wferr.WF4105
	WF4106 = wferr.WF4106
	WF4107 = wferr.WF4107
	WF4110 = wferr.WF4110
	WF4111 = wferr.WF4111
	WF4112 = wferr.WF4112
	WF4113 = wferr.WF4113
	WF4102 = wferr.WF4102
	WF4103 = wferr.WF4103

	WF7000 = wferr.WF7000
	WF7001 = wferr.WF7001
	WF7002 = wferr.WF7002
	WF7003 = wferr.WF7003
	WF7007 = wferr.WF7007
	WF7010 = wferr.WF7010
	WF7012 = wferr.WF7012

	WF2001 = wferr.WF2001
	WF2002 = wferr.WF2002
	WF2003 = wferr.WF2003
	WF2004 = wferr.WF2004
	WF2005 = wferr.WF2005
	WF2006 = wferr.WF2006
	WF2007 = wferr.WF2007

	WF6300 = wferr.WF6300
	WF6301 = wferr.WF6301
	WF6302 = wferr.WF6302
	WF6303 = wferr.WF6303

	WF6200 = wferr.WF6200
	WF6201 = wferr.WF6201
	WF6202 = wferr.WF6202

	WF6500 = wferr.WF6500
	WF6501 = wferr.WF6501
	WF6502 = wferr.WF6502
	WF6503 = wferr.WF6503

	WF6400 = wferr.WF6400
	WF6401 = wferr.WF6401
	WF6402 = wferr.WF6402
	WF6403 = wferr.WF6403

	WF6600 = wferr.WF6600
	WF6601 = wferr.WF6601
	WF6602 = wferr.WF6602
	WF6603 = wferr.WF6603
	WF6604 = wferr.WF6604
	WF6605 = wferr.WF6605
	WF6606 = wferr.WF6606

	WF9001 = wferr.WF9001
	WF9002 = wferr.WF9002
	WF9003 = wferr.WF9003
	WF9004 = wferr.WF9004
	WF9005 = wferr.WF9005
	WF9006 = wferr.WF9006

	WF3001 = wferr.WF3001
	WF3002 = wferr.WF3002
	WF3003 = wferr.WF3003
	WF3004 = wferr.WF3004
	WF3005 = wferr.WF3005
	WF3006 = wferr.WF3006
	WF8100 = wferr.WF8100
	WF8101 = wferr.WF8101
	WF8102 = wferr.WF8102
	WF8103 = wferr.WF8103
	WF8104 = wferr.WF8104

	WF6100 = wferr.WF6100
	WF6101 = wferr.WF6101
	WF6102 = wferr.WF6102
	WF6103 = wferr.WF6103

	WF6000 = wferr.WF6000
	WF6001 = wferr.WF6001
	WF6002 = wferr.WF6002
	WF6003 = wferr.WF6003

	WF3201 = wferr.WF3201
	WF3202 = wferr.WF3202
	WF3203 = wferr.WF3203
	WF3204 = wferr.WF3204
	WF3205 = wferr.WF3205
	WF3206 = wferr.WF3206
	WF3207 = wferr.WF3207

	WF3301 = wferr.WF3301
	WF3302 = wferr.WF3302
	WF3303 = wferr.WF3303
	WF3304 = wferr.WF3304
	WF3305 = wferr.WF3305
	WF3306 = wferr.WF3306

	WF3401 = wferr.WF3401
	WF3402 = wferr.WF3402
	WF3403 = wferr.WF3403
	WF3404 = wferr.WF3404

	WF3501 = wferr.WF3501
	WF3502 = wferr.WF3502
	WF3601 = wferr.WF3601
	WF3602 = wferr.WF3602
	WF3603 = wferr.WF3603
	WF3604 = wferr.WF3604

	WF3701 = wferr.WF3701
	WF3702 = wferr.WF3702
	WF3703 = wferr.WF3703

	WF3801 = wferr.WF3801
	WF3802 = wferr.WF3802
	WF3803 = wferr.WF3803
	WF3804 = wferr.WF3804
	WF3805 = wferr.WF3805
	WF3806 = wferr.WF3806
	WF3807 = wferr.WF3807
	WF3808 = wferr.WF3808
	WF3809 = wferr.WF3809
	WF3810 = wferr.WF3810
	WF3811 = wferr.WF3811
	WF3812 = wferr.WF3812

	WF3901 = wferr.WF3901
	WF3902 = wferr.WF3902
	WF3903 = wferr.WF3903
	WF3904 = wferr.WF3904

	WF5401 = wferr.WF5401
	WF5402 = wferr.WF5402
	WF5403 = wferr.WF5403
	WF5404 = wferr.WF5404
	WF5405 = wferr.WF5405
	WF5406 = wferr.WF5406
	WF5407 = wferr.WF5407

	WF5501 = wferr.WF5501
	WF5502 = wferr.WF5502
	WF5503 = wferr.WF5503
	WF5504 = wferr.WF5504
	WF5505 = wferr.WF5505
	WF5506 = wferr.WF5506

	WF5301 = wferr.WF5301
	WF5302 = wferr.WF5302
	WF5303 = wferr.WF5303
	WF5304 = wferr.WF5304
	WF5305 = wferr.WF5305
	WF5306 = wferr.WF5306

	WF5201 = wferr.WF5201
	WF5202 = wferr.WF5202
	WF5203 = wferr.WF5203
	WF5204 = wferr.WF5204
	WF5205 = wferr.WF5205
	WF5206 = wferr.WF5206

	WF5101 = wferr.WF5101
	WF5102 = wferr.WF5102
	WF5103 = wferr.WF5103
	WF5104 = wferr.WF5104
	WF5105 = wferr.WF5105
	WF5106 = wferr.WF5106
	WF5107 = wferr.WF5107

	WF8001 = wferr.WF8001
	WF8002 = wferr.WF8002
	WF8003 = wferr.WF8003
	WF7101 = wferr.WF7101
	WF7201 = wferr.WF7201
	WF7202 = wferr.WF7202
	WF7203 = wferr.WF7203
	WF7204 = wferr.WF7204
	WF7205 = wferr.WF7205
)

// CodeOf returns the WF error code of err, or "" when it carries none.
func CodeOf(err error) WFCode { return wferr.CodeOf(err) }

func newWFErr(code WFCode, op, msg, hint string) *WFError {
	return wferr.New(code, op, msg, hint)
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
	e.Cycle = ids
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
