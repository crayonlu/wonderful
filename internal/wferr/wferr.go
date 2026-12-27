// Package wferr holds the shared WF error type so leaf packages (wfcore,
// wfcore/message, ...) can all use one stable error vocabulary without import cycles.
package wferr

import (
	"errors"
	"fmt"
)

// WFCode is a stable wonderful error code.
type WFCode string

const (
	WF1001 WFCode = "WF1001" // unknown plugin id
	WF1002 WFCode = "WF1002" // missing dependency
	WF1003 WFCode = "WF1003" // capability conflict
	WF1004 WFCode = "WF1004" // dependency cycle
	WF1005 WFCode = "WF1005" // unavailable plugin / ABI mismatch
	WF1006 WFCode = "WF1006" // plugin init failed
	WF1007 WFCode = "WF1007" // capability denied
	WF1008 WFCode = "WF1008" // config: unknown key
	WF1009 WFCode = "WF1009" // config: invalid value / missing interpolation variable
	WF1010 WFCode = "WF1010" // config: missing required key
	WF1011 WFCode = "WF1011" // config: managed pin conflict
	WF1012 WFCode = "WF1012" // config: unknown preset
	WF1013 WFCode = "WF1013" // plugin: untrusted external plugin

	WF4001 WFCode = "WF4001" // message: unpaired tool call
	WF4002 WFCode = "WF4002" // message: duplicate/orphan tool result id
	WF4003 WFCode = "WF4003" // message: system prefix bytes drift
	WF4004 WFCode = "WF4004" // message: stale generation delta

	WF4101 WFCode = "WF4101" // events: schema version mismatch

	WF4201 WFCode = "WF4201" // compaction: summary input too long
	WF4202 WFCode = "WF4202" // compaction: summary truncated (length stop)
	WF4203 WFCode = "WF4203" // compaction: failure ladder exhausted
	WF4204 WFCode = "WF4204" // compaction: no valid cut point
	WF4205 WFCode = "WF4205" // compaction: cancelled

	WF4301 WFCode = "WF4301" // memory: path escapes the scope root
	WF4302 WFCode = "WF4302" // memory: invalid name or scope
	WF4303 WFCode = "WF4303" // memory: proposal not found
	WF4304 WFCode = "WF4304" // memory: proposal already decided / write conflict
	WF4305 WFCode = "WF4305" // memory: index rebuild failed

	WF4401 WFCode = "WF4401" // prompt: invalid template / unknown or missing placeholder
	WF4402 WFCode = "WF4402" // prompt: import cycle or depth exceeded
	WF4403 WFCode = "WF4403" // prompt: instruction file unreadable

	WF4410 WFCode = "WF4410" // search: empty query
	WF4411 WFCode = "WF4411" // search: index query failed
	WF4412 WFCode = "WF4412" // search: reindex lease is held by another writer

	WF4104 WFCode = "WF4104" // skills: invalid, unreadable or unknown skill
	WF4105 WFCode = "WF4105" // skills: summary budget exceeded
	WF4106 WFCode = "WF4106" // skills: summary template lost a required placeholder
	WF4107 WFCode = "WF4107" // attach: PDF page range or renderer problem

	WF4110 WFCode = "WF4110" // tokens: budget cap would be exceeded
	WF4111 WFCode = "WF4111" // tokens: meter anchor is stale
	WF4112 WFCode = "WF4112" // tokens: usage ledger unavailable (fail-closed)
	WF4113 WFCode = "WF4113" // tokens: invalid meter configuration
	WF4102 WFCode = "WF4102" // events: channel lag threshold
	WF4103 WFCode = "WF4103" // events: stale generation delta (event gate)

	WF7000 WFCode = "WF7000" // session is closed
	WF7001 WFCode = "WF7001" // session replay cannot reproduce the recorded plugin graph
	WF7002 WFCode = "WF7002" // durable storage failure
	WF7003 WFCode = "WF7003" // durable record invalid
	WF7007 WFCode = "WF7007" // durable commit outcome unknown
	WF7010 WFCode = "WF7010" // durable schema ahead of this binary
	WF7012 WFCode = "WF7012" // durable commit queue full

	WF2001 WFCode = "WF2001" // provider: quota/billing fail-fast
	WF2002 WFCode = "WF2002" // provider: retry exhausted
	WF2003 WFCode = "WF2003" // provider: tool-argument repair rejected
	WF2004 WFCode = "WF2004" // provider: bad SSE frame over threshold
	WF2005 WFCode = "WF2005" // provider: retired model
	WF2006 WFCode = "WF2006" // provider: unknown wire format / provider
	WF2007 WFCode = "WF2007" // provider: kind misconfigured (missing/invalid option or wire)

	WF6300 WFCode = "WF6300" // credentials: reference not found
	WF6301 WFCode = "WF6301" // credentials: file mode too loose
	WF6302 WFCode = "WF6302" // credentials: atomic write failed
	WF6303 WFCode = "WF6303" // credentials: secret would leak into config/log

	WF6200 WFCode = "WF6200" // redact: invalid detector configuration
	WF6201 WFCode = "WF6201" // redact: disabled (warning)
	WF6202 WFCode = "WF6202" // redact: restore collision or unknown placeholder

	WF6500 WFCode = "WF6500" // policy: malformed requirements file
	WF6501 WFCode = "WF6501" // policy: locked key not owned by the managed layer
	WF6502 WFCode = "WF6502" // policy: managed layer failed validation
	WF6503 WFCode = "WF6503" // policy: project resources requested without trust

	WF6400 WFCode = "WF6400" // hooks: invalid event name or hook config
	WF6401 WFCode = "WF6401" // hooks: hook timed out (fail-open)
	WF6402 WFCode = "WF6402" // hooks: chained input cannot be merged (fail-open)
	WF6403 WFCode = "WF6403" // hooks: PreToolUse denied the call

	WF6600 WFCode = "WF6600" // mcp: invalid server configuration
	WF6601 WFCode = "WF6601" // mcp: handshake or capability negotiation failed
	WF6602 WFCode = "WF6602" // mcp: tool-name namespace collision
	WF6603 WFCode = "WF6603" // mcp: NDJSON frame exceeded the byte limit
	WF6604 WFCode = "WF6604" // mcp: reconnect budget exhausted
	WF6605 WFCode = "WF6605" // mcp.oauth: discovery, registration, authorization or refresh failed
	WF6606 WFCode = "WF6606" // mcp: JSON-RPC error response from server (non-retryable)

	WF9001 WFCode = "WF9001" // engine: loop-guard reminder
	WF9002 WFCode = "WF9002" // engine: loop-guard pause
	WF9003 WFCode = "WF9003" // engine: interrupt left a tool call unclosed
	WF9004 WFCode = "WF9004" // engine: unknown chain
	WF9005 WFCode = "WF9005" // engine: chain already running
	WF9006 WFCode = "WF9006" // engine: compaction failed or failed to persist (fallback)

	WF3001 WFCode = "WF3001" // tool: invalid schema/args
	WF3002 WFCode = "WF3002" // tool: unknown name
	WF3003 WFCode = "WF3003" // tool: parallel-safety inconsistency
	WF3004 WFCode = "WF3004" // tool: panic/failure
	WF3005 WFCode = "WF3005" // tool: output shaping failure
	WF3006 WFCode = "WF3006" // tool: call truncated by the output token limit
	WF8100 WFCode = "WF8100" // control: generic dispatch failure
	WF8101 WFCode = "WF8101" // control: unknown operation
	WF8102 WFCode = "WF8102" // control: invalid arguments
	WF8103 WFCode = "WF8103" // control: operation unavailable (no live seam)
	WF8104 WFCode = "WF8104" // control: missing capability

	WF6100 WFCode = "WF6100" // sandbox: invalid or unenforceable policy
	WF6101 WFCode = "WF6101" // sandbox: profile off without yolo approval
	WF6102 WFCode = "WF6102" // sandbox: backend unavailable or confinement failed
	WF6103 WFCode = "WF6103" // sandbox: capability not declared by the plugin

	WF6000 WFCode = "WF6000" // approval: invalid configuration
	WF6001 WFCode = "WF6001" // approval denied
	WF6002 WFCode = "WF6002" // approval needed but no interactive channel
	WF6003 WFCode = "WF6003" // approval channel closed or timed out

	WF3201 WFCode = "WF3201" // fs: ambiguous match
	WF3202 WFCode = "WF3202" // fs: path outside workspace
	WF3203 WFCode = "WF3203" // fs: stale file (read-after-modified)
	WF3204 WFCode = "WF3204" // fs: no change
	WF3205 WFCode = "WF3205" // fs: not found in file
	WF3206 WFCode = "WF3206" // fs: overlapping edits
	WF3207 WFCode = "WF3207" // fs: file not found

	WF3301 WFCode = "WF3301" // shell: command failed
	WF3302 WFCode = "WF3302" // shell: timed out
	WF3303 WFCode = "WF3303" // shell: job not found
	WF3304 WFCode = "WF3304" // shell: background disabled
	WF3305 WFCode = "WF3305" // shell: cwd outside workspace
	WF3306 WFCode = "WF3306" // shell: output spill failed

	WF3401 WFCode = "WF3401" // search: invalid pattern
	WF3402 WFCode = "WF3402" // search: path outside workspace
	WF3403 WFCode = "WF3403" // search: backend unavailable
	WF3404 WFCode = "WF3404" // search: output spill failed

	WF3501 WFCode = "WF3501" // todo: duplicate id
	WF3502 WFCode = "WF3502" // todo: empty content
	WF3601 WFCode = "WF3601" // plan: illegal transition
	WF3602 WFCode = "WF3602" // plan: write blocked
	WF3603 WFCode = "WF3603" // plan: invalid plan.md
	WF3604 WFCode = "WF3604" // plan: approval required

	WF3701 WFCode = "WF3701" // ask: duplicate question id
	WF3702 WFCode = "WF3702" // ask: interaction unavailable
	WF3703 WFCode = "WF3703" // ask: invalid options/questions

	WF3801 WFCode = "WF3801" // web: invalid URL
	WF3802 WFCode = "WF3802" // web: blocked address
	WF3803 WFCode = "WF3803" // web: response too large
	WF3804 WFCode = "WF3804" // web: too many redirects
	WF3805 WFCode = "WF3805" // web: timeout
	WF3806 WFCode = "WF3806" // web: unsupported scheme
	WF3807 WFCode = "WF3807" // web: search provider not configured
	WF3808 WFCode = "WF3808" // web: provider response invalid
	WF3809 WFCode = "WF3809" // web: provider HTTP error
	WF3810 WFCode = "WF3810" // web: request failed
	WF3811 WFCode = "WF3811" // web: unsupported content type
	WF3812 WFCode = "WF3812" // web: invalid request

	WF3901 WFCode = "WF3901" // output: unknown spill token
	WF3902 WFCode = "WF3902" // output: spill write failed
	WF3903 WFCode = "WF3903" // output: recall offset out of range
	WF3904 WFCode = "WF3904" // output: invalid grep pattern

	WF5401 WFCode = "WF5401" // continue: no candidate session
	WF5402 WFCode = "WF5402" // continue: session is busy
	WF5403 WFCode = "WF5403" // continue: ambiguous candidates, use --pick
	WF5404 WFCode = "WF5404" // continue: same session already continuing
	WF5405 WFCode = "WF5405" // continue: state source is unreadable
	WF5406 WFCode = "WF5406" // continue: cross-session cwd mismatch
	WF5407 WFCode = "WF5407" // continue: no resendable request snapshot

	WF5501 WFCode = "WF5501" // team: task not found
	WF5502 WFCode = "WF5502" // team: stale revision
	WF5503 WFCode = "WF5503" // team: unauthorized mutation
	WF5504 WFCode = "WF5504" // team: dependency cycle or not ready
	WF5505 WFCode = "WF5505" // team: member is not in the tree
	WF5506 WFCode = "WF5506" // team: task limit reached

	WF5301 WFCode = "WF5301" // schedule: invalid timing or rule
	WF5302 WFCode = "WF5302" // schedule: delivery target missing
	WF5303 WFCode = "WF5303" // schedule: goal rounds exhausted
	WF5304 WFCode = "WF5304" // schedule: blocked goal has no reason
	WF5305 WFCode = "WF5305" // schedule: goal not found
	WF5306 WFCode = "WF5306" // schedule: goal needs a manual resume

	WF5201 WFCode = "WF5201" // workflow: cycle in the DAG
	WF5202 WFCode = "WF5202" // workflow: unknown dependency or invalid definition
	WF5203 WFCode = "WF5203" // workflow: input is not a restricted AST
	WF5204 WFCode = "WF5204" // workflow: graph hash mismatch on resume
	WF5205 WFCode = "WF5205" // workflow: verifier returned no valid verdict
	WF5206 WFCode = "WF5206" // workflow: node or layer failed

	WF5107 WFCode = "WF5107" // subagent: external agent binary not installed
	WF5101 WFCode = "WF5101" // subagent: invalid spawn
	WF5102 WFCode = "WF5102" // subagent: capacity exceeded
	WF5103 WFCode = "WF5103" // subagent: duplicate name
	WF5104 WFCode = "WF5104" // subagent: unknown id
	WF5105 WFCode = "WF5105" // subagent: depth/kind not allowed
	WF5106 WFCode = "WF5106" // subagent: external backend is not continuable

	WF8001 WFCode = "WF8001" // interop: unknown output format
	WF8002 WFCode = "WF8002" // interop: event serialization failed
	WF8003 WFCode = "WF8003" // interop: missing prompt / bad invocation

	WF7101 WFCode = "WF7101" // attach: image rejected (size, pixels, corrupt, format)

	WF7201 WFCode = "WF7201" // rewind: checkpoint not found
	WF7202 WFCode = "WF7202" // rewind: shadow repository corrupt
	WF7203 WFCode = "WF7203" // rewind: target tree cannot be checked out
	WF7204 WFCode = "WF7204" // rewind: side-effect scan incomplete
	WF7205 WFCode = "WF7205" // rewind: session is busy (working or needs_input)
)

// WFError is a typed, actionable error with a stable code.
type WFError struct {
	Code  WFCode
	Op    string // short machine operation, e.g. "unknown_plugin"
	Msg   string
	Hint  string
	Cycle []string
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

// New builds a WFError.
func New(code WFCode, op, msg, hint string) *WFError {
	return &WFError{Code: code, Op: op, Msg: msg, Hint: hint}
}
