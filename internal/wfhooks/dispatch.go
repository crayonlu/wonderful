package wfhooks

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Decision is the aggregated outcome of one event's hook chain.
type Decision int

const (
	Allow Decision = iota
	Deny
	Block
)

func (d Decision) String() string {
	switch d {
	case Deny:
		return "deny"
	case Block:
		return "block"
	default:
		return "allow"
	}
}

// Event is the payload a hook receives.
type Event struct {
	Name       EventName
	ToolName   string
	ToolInput  json.RawMessage
	ToolOutput string
	Prompt     string
	SessionID  string
	Cwd        string
	Extra      map[string]any
}

// Outcome is what the caller acts on.
type Outcome struct {
	Decision          Decision
	Reason            string
	UpdatedInput      json.RawMessage
	AdditionalContext []string
	Failed            []string
}

// Result is one hook's answer.
type Result struct {
	Decision          Decision
	Reason            string
	UpdatedInput      json.RawMessage
	AdditionalContext []string
}

// Runner executes one hook and returns its result. An error means "this hook
// failed", which the dispatcher treats as fail-open.
type Runner func(ctx context.Context, h Hook, payload []byte) (Result, error)

// Dispatcher runs hook chains for one process.
type Dispatcher struct {
	mu     sync.RWMutex
	hooks  map[EventName][]Hook
	runner Runner
	// Observer receives HookFired / HookFailed capability events. It never sees
	// command output.
	Observer func(wfcore.CapabilityEvent)
}

// New builds a dispatcher over the given hooks.
func New(hooks []Hook) *Dispatcher {
	d := &Dispatcher{hooks: map[EventName][]Hook{}, runner: RunCommand}
	d.add(hooks)
	return d
}

func (d *Dispatcher) add(hooks []Hook) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, h := range hooks {
		d.hooks[h.Event] = append(d.hooks[h.Event], h)
	}
}

// SetRunner replaces the command runner (tests inject a scripted one).
func (d *Dispatcher) SetRunner(r Runner) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r != nil {
		d.runner = r
	}
}

// Add appends hooks to the chain.
func (d *Dispatcher) Add(hooks []Hook) { d.add(hooks) }

// Hooks returns the configured hooks for an event, in order.
func (d *Dispatcher) Hooks(ev EventName) []Hook {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return append([]Hook(nil), d.hooks[ev]...)
}

// Has reports whether any hook is configured for an event.
func (d *Dispatcher) Has(ev EventName) bool { return len(d.Hooks(ev)) > 0 }

// Run executes the chain. Hooks run serially; the n-th hook sees the n-th-1
// updatedInput. A failing hook is skipped (fail-open) and reported in Failed.
func (d *Dispatcher) Run(ctx context.Context, ev *Event) Outcome {
	out := Outcome{Decision: Allow}
	if ev == nil {
		return out
	}
	hooks := d.Hooks(ev.Name)
	if len(hooks) == 0 {
		return out
	}
	d.mu.RLock()
	runner := d.runner
	d.mu.RUnlock()

	input := ev.ToolInput
	for _, h := range hooks {
		if !matchTool(h.Matcher, ev.ToolName) {
			continue
		}
		payload, err := buildPayload(ev, input)
		if err != nil {
			out.Failed = append(out.Failed, h.ID())
			d.observe(wfcore.HookFailed{Event: string(ev.Name), Hook: h.ID(), Reason: "payload"})
			continue
		}
		res, err := runner(ctx, h, payload)
		if err != nil {
			out.Failed = append(out.Failed, h.ID())
			d.observe(wfcore.HookFailed{Event: string(ev.Name), Hook: h.ID(), Reason: err.Error()})
			continue
		}
		if res.Decision == Deny || res.Decision == Block {
			d.observe(wfcore.HookFired{Event: string(ev.Name), Hook: h.ID(), Decision: res.Decision.String()})
			if ev.Name.Gating() {
				out.Decision = res.Decision
				out.Reason = res.Reason
				out.UpdatedInput = input
				return out
			}
			// Every other event only advises.
			if res.Reason != "" {
				out.AdditionalContext = append(out.AdditionalContext, res.Reason)
			}
			continue
		}
		d.observe(wfcore.HookFired{Event: string(ev.Name), Hook: h.ID(), Decision: res.Decision.String()})
		if len(res.UpdatedInput) > 0 {
			input = res.UpdatedInput
			out.UpdatedInput = input
		}
		out.AdditionalContext = append(out.AdditionalContext, res.AdditionalContext...)
	}
	return out
}

func (d *Dispatcher) observe(ev wfcore.CapabilityEvent) {
	if d.Observer != nil {
		d.Observer(ev)
	}
}

// matchTool applies a matcher: empty matches everything, otherwise a regular
// expression over the tool name (Claude semantics).
func matchTool(matcher, name string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	re, err := regexp.Compile(matcher)
	if err != nil {
		return matcher == name
	}
	return re.MatchString(name)
}

func buildPayload(ev *Event, input json.RawMessage) ([]byte, error) {
	body := map[string]any{
		"hook_event_name": string(ev.Name),
		"session_id":      ev.SessionID,
		"cwd":             ev.Cwd,
	}
	if ev.ToolName != "" {
		body["tool_name"] = ev.ToolName
	}
	if len(input) > 0 {
		var decoded any
		if err := json.Unmarshal(input, &decoded); err != nil {
			body["tool_input"] = string(input)
		} else {
			body["tool_input"] = decoded
		}
	}
	if ev.ToolOutput != "" {
		body["tool_output"] = ev.ToolOutput
	}
	if ev.Prompt != "" {
		body["prompt"] = ev.Prompt
	}
	for k, v := range ev.Extra {
		body[k] = v
	}
	return json.Marshal(body)
}

// Timeout bounds one hook's wall clock.
func Timeout(h Hook) time.Duration { return time.Duration(h.timeoutMS()) * time.Millisecond }

// normalizeDecision reads the several shapes a hook may emit.
func normalizeDecision(raw map[string]any) (Decision, string, json.RawMessage, []string) {
	dec := Allow
	reason, _ := raw["reason"].(string)

	switch v := raw["decision"].(type) {
	case string:
		switch strings.ToLower(v) {
		case "deny", "block":
			dec = Deny
		case "ask":
			dec = Deny
		}
	}
	if hso, ok := raw["hookSpecificOutput"].(map[string]any); ok {
		if s, _ := hso["permissionDecision"].(string); s != "" {
			switch strings.ToLower(s) {
			case "deny", "ask":
				dec = Deny
			}
		}
		if s, _ := hso["permissionDecisionReason"].(string); s != "" && reason == "" {
			reason = s
		}
	}
	if v, ok := raw["continue"].(bool); ok && !v {
		dec = Deny
	}

	var updated json.RawMessage
	for _, key := range []string{"updatedInput", "updated_input"} {
		if v, ok := raw[key]; ok && v != nil {
			if b, err := json.Marshal(v); err == nil {
				updated = b
			}
			break
		}
	}

	var ctxParts []string
	switch v := raw["additionalContext"].(type) {
	case string:
		if v != "" {
			ctxParts = append(ctxParts, v)
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				ctxParts = append(ctxParts, s)
			}
		}
	}
	return dec, reason, updated, ctxParts
}
