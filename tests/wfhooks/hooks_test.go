package wfhooks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfhooks"
)

func scripted(fn func(h wfhooks.Hook, payload map[string]any) wfhooks.Result) *wfhooks.Dispatcher {
	d := wfhooks.New(nil)
	d.SetRunner(func(_ context.Context, h wfhooks.Hook, payload []byte) (wfhooks.Result, error) {
		return fn(h, eventJSONForTest(payload)), nil
	})
	return d
}

func eventJSONForTest(payload []byte) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(payload, &m)
	return m
}

// AC-04: all three spellings and grok's aliases resolve to one event.
func TestEventNameAliasesResolve(t *testing.T) {
	snake := func(s string) string {
		var b strings.Builder
		for i, r := range s {
			if r >= 'A' && r <= 'Z' {
				if i > 0 {
					b.WriteByte('_')
				}
				b.WriteRune(r + 'a' - 'A')
				continue
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	camel := func(s string) string {
		if s == "" {
			return s
		}
		return strings.ToLower(s[:1]) + s[1:]
	}
	for _, want := range wfhooks.AllEvents {
		for _, spelling := range []string{string(want), snake(string(want)), camel(string(want)), strings.ToUpper(string(want))} {
			got, ok := wfhooks.ParseEvent(spelling)
			if !ok || got != want {
				t.Fatalf("%q resolved to %q (ok=%v), want %q", spelling, got, ok, want)
			}
		}
	}
	if _, ok := wfhooks.ParseEvent("NotAnEvent"); ok {
		t.Fatal("unknown event resolved")
	}
	if got, ok := wfhooks.ParseEvent("beforeShellExecution"); !ok || got != wfhooks.PreToolUse {
		t.Fatalf("grok alias = %q (%v)", got, ok)
	}
}

// AC-02: exit 2 blocks PreToolUse; the same denial on another event is advice.
func TestExitCodeTwoBlocksPreTool(t *testing.T) {
	hooks := []wfhooks.Hook{{Event: wfhooks.PreToolUse, Command: "exit 2"}}
	d := wfhooks.New(hooks)
	out := d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "write"})
	if out.Decision != wfhooks.Deny {
		t.Fatalf("decision = %v, want deny", out.Decision)
	}
	hooks = []wfhooks.Hook{{Event: wfhooks.PostToolUse, Command: "echo 'blocked because reasons' >&2; exit 2"}}
	d = wfhooks.New(hooks)
	out = d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PostToolUse, ToolName: "write"})
	if out.Decision != wfhooks.Allow {
		t.Fatalf("post deny decision = %v, want allow", out.Decision)
	}
	if len(out.AdditionalContext) == 0 {
		t.Fatal("post deny lost its reason")
	}
}

// AC-02: only PreToolUse may stop a tool; every other event is context, except
// the two control-flow events (PreCompact, Stop) whose decision is preserved.
func TestConformanceOnlyPreToolCanDeny(t *testing.T) {
	for _, ev := range wfhooks.AllEvents {
		d := wfhooks.New([]wfhooks.Hook{{Event: ev, Command: "x"}})
		d.SetRunner(func(context.Context, wfhooks.Hook, []byte) (wfhooks.Result, error) {
			return wfhooks.Result{Decision: wfhooks.Block, Reason: "no"}, nil
		})
		out := d.Run(context.Background(), &wfhooks.Event{Name: ev, ToolName: "write"})
		switch ev {
		case wfhooks.PreToolUse, wfhooks.PreCompact, wfhooks.Stop:
			if out.Decision == wfhooks.Allow {
				t.Fatalf("%s lost its gating decision", ev)
			}
		default:
			if out.Decision != wfhooks.Allow {
				t.Fatalf("%s blocked with %v; only PreToolUse gates tools", ev, out.Decision)
			}
			if len(out.AdditionalContext) == 0 {
				t.Fatalf("%s deny did not become context", ev)
			}
		}
	}
}

// AC-03: a failing hook is skipped and reported; the run continues.
func TestConformanceErrorFailsOpen(t *testing.T) {
	var observed []wfcore.CapabilityEvent
	d := wfhooks.New([]wfhooks.Hook{{Event: wfhooks.PreToolUse, Command: "boom"}})
	d.Observer = func(ev wfcore.CapabilityEvent) { observed = append(observed, ev) }
	d.SetRunner(func(context.Context, wfhooks.Hook, []byte) (wfhooks.Result, error) {
		return wfhooks.Result{}, fmt.Errorf("spawn failed")
	})
	out := d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "write"})
	if out.Decision != wfhooks.Allow {
		t.Fatalf("decision = %v, want allow", out.Decision)
	}
	if len(out.Failed) != 1 {
		t.Fatalf("failed = %v", out.Failed)
	}
	if len(observed) != 1 {
		t.Fatalf("events = %d", len(observed))
	}
	if _, ok := observed[0].(wfcore.HookFailed); !ok {
		t.Fatalf("event = %T, want HookFailed", observed[0])
	}
}

func TestHookCrashFailsOpen(t *testing.T) {
	d := wfhooks.New([]wfhooks.Hook{{Event: wfhooks.PreToolUse, Command: "exit 7"}})
	out := d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "write"})
	if out.Decision != wfhooks.Allow || len(out.Failed) != 1 {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestHookTimeoutWF6401(t *testing.T) {
	d := wfhooks.New([]wfhooks.Hook{{Event: wfhooks.PreToolUse, Command: "sleep 5", TimeoutMS: 10}})
	start := time.Now()
	out := d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "write"})
	if out.Decision != wfhooks.Allow {
		t.Fatalf("decision = %v", out.Decision)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeout was not enforced: %v", time.Since(start))
	}
	if len(out.Failed) != 1 {
		t.Fatalf("failed = %v", out.Failed)
	}
}

func TestInvalidJSONFailsOpen(t *testing.T) {
	d := wfhooks.New([]wfhooks.Hook{{Event: wfhooks.PreToolUse, Command: `printf '{"decision":'`}})
	out := d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "write"})
	if out.Decision != wfhooks.Allow || len(out.Failed) != 1 {
		t.Fatalf("outcome = %+v", out)
	}
}

// AC-01: every event fires its hooks in registration order.
func TestConformanceAllEventsFireInOrder(t *testing.T) {
	for _, ev := range wfhooks.AllEvents {
		var seen []string
		d := wfhooks.New([]wfhooks.Hook{
			{Event: ev, Command: "first", Matcher: ""},
			{Event: ev, Command: "second", Matcher: ""},
		})
		d.SetRunner(func(_ context.Context, h wfhooks.Hook, payload []byte) (wfhooks.Result, error) {
			if got := eventJSONForTest(payload)["hook_event_name"]; got != string(ev) {
				t.Fatalf("payload event = %v, want %s", got, ev)
			}
			seen = append(seen, h.Command)
			return wfhooks.Result{Decision: wfhooks.Allow}, nil
		})
		d.Run(context.Background(), &wfhooks.Event{Name: ev})
		if len(seen) != 2 || seen[0] != "first" || seen[1] != "second" {
			t.Fatalf("%s order = %v", ev, seen)
		}
	}
}

// AC-04: the n-th hook sees the n-th-1 updatedInput and the final value wins.
func TestChainUpdatedInputOrder(t *testing.T) {
	d := wfhooks.New([]wfhooks.Hook{
		{Event: wfhooks.PreToolUse, Command: "h1"},
		{Event: wfhooks.PreToolUse, Command: "h2"},
		{Event: wfhooks.PreToolUse, Command: "h3"},
	})
	var seen []map[string]any
	d.SetRunner(func(_ context.Context, h wfhooks.Hook, payload []byte) (wfhooks.Result, error) {
		body := eventJSONForTest(payload)
		input, _ := body["tool_input"].(map[string]any)
		seen = append(seen, input)
		next := map[string]any{}
		for k, v := range input {
			next[k] = v
		}
		next[h.Command] = true
		b, _ := json.Marshal(next)
		return wfhooks.Result{Decision: wfhooks.Allow, UpdatedInput: b}, nil
	})
	out := d.Run(context.Background(), &wfhooks.Event{
		Name: wfhooks.PreToolUse, ToolName: "write", ToolInput: json.RawMessage(`{"a":1}`),
	})
	if len(seen) != 3 {
		t.Fatalf("hooks ran %d times", len(seen))
	}
	if _, ok := seen[1]["h1"]; !ok {
		t.Fatalf("second hook did not see the first update: %v", seen[1])
	}
	if _, ok := seen[2]["h2"]; !ok {
		t.Fatalf("third hook did not see the second update: %v", seen[2])
	}
	var final map[string]any
	if err := json.Unmarshal(out.UpdatedInput, &final); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"a", "h1", "h2", "h3"} {
		if _, ok := final[k]; !ok {
			t.Fatalf("final input lost %q: %v", k, final)
		}
	}
}

func TestMatcherFiltersTools(t *testing.T) {
	d := wfhooks.New([]wfhooks.Hook{{Event: wfhooks.PreToolUse, Matcher: "^write$", Command: "x"}})
	ran := 0
	d.SetRunner(func(context.Context, wfhooks.Hook, []byte) (wfhooks.Result, error) {
		ran++
		return wfhooks.Result{Decision: wfhooks.Deny, Reason: "nope"}, nil
	})
	if out := d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "read"}); out.Decision != wfhooks.Allow || ran != 0 {
		t.Fatalf("matcher did not skip read: %+v ran=%d", out, ran)
	}
	if out := d.Run(context.Background(), &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "write"}); out.Decision != wfhooks.Deny {
		t.Fatalf("matcher did not match write: %+v", out)
	}
}

// AC-04: a Claude settings.json loads, including camelCase event keys.
func TestLoadClaudeJSONAndTOML(t *testing.T) {
	dir := t.TempDir()
	claude := filepath.Join(dir, "settings.json")
	body := `{"hooks":{
		"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"check.sh","timeout":1500}]}],
		"preToolUse":[{"matcher":"Write","command":"flat.sh"}]
	}}`
	if err := os.WriteFile(claude, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks, skipped, err := wfhooks.LoadJSON(claude)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("unexpected skipped events: %v", skipped)
	}
	if len(hooks) != 2 {
		t.Fatalf("hooks = %d, want 2", len(hooks))
	}
	for _, h := range hooks {
		if h.Event != wfhooks.PreToolUse {
			t.Fatalf("event = %q", h.Event)
		}
	}
	if hooks[0].TimeoutMS != 1500 || hooks[0].Command != "check.sh" {
		t.Fatalf("nested hook = %+v", hooks[0])
	}

	tomlPath := filepath.Join(dir, "wf.toml")
	tomlBody := "[[hooks.PostToolUse]]\nmatcher = \"Edit\"\ncommand = \"notify.sh\"\ntimeout_ms = 900\n"
	if err := os.WriteFile(tomlPath, []byte(tomlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks, skipped, err = wfhooks.LoadTOML(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("unexpected skipped events: %v", skipped)
	}
	if len(hooks) != 1 || hooks[0].Event != wfhooks.PostToolUse || hooks[0].TimeoutMS != 900 {
		t.Fatalf("toml hooks = %+v", hooks)
	}

	// Forward compatibility: a Claude release may add events we do not know.
	// They are reported, not fatal, so one new name cannot disable every hook.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"hooks":{"Nope":[{"command":"x"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks, skipped, err = wfhooks.LoadJSON(bad)
	if err != nil {
		t.Fatalf("unknown event must not fail loading: %v", err)
	}
	if len(hooks) != 0 || len(skipped) != 1 || skipped[0] != "Nope" {
		t.Fatalf("hooks=%v skipped=%v", hooks, skipped)
	}
	// A real current Claude event we accept but do not dispatch yet.
	cur := filepath.Join(dir, "current.json")
	if err := os.WriteFile(cur, []byte(`{"hooks":{"StopFailure":[{"command":"x"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks, skipped, err = wfhooks.LoadJSON(cur)
	if err != nil || len(hooks) != 1 || hooks[0].Event != wfhooks.StopFailure || len(skipped) != 0 {
		t.Fatalf("StopFailure load = %v %v %v", hooks, skipped, err)
	}
}

// AC-01: PreCompact refusal is preserved for the engine gate.
func TestEnginePreCompactGate(t *testing.T) {
	d := wfhooks.New([]wfhooks.Hook{{Event: wfhooks.PreCompact, Command: "x"}})
	d.SetRunner(func(context.Context, wfhooks.Hook, []byte) (wfhooks.Result, error) {
		return wfhooks.Result{Decision: wfhooks.Deny, Reason: "not now"}, nil
	})
	eng := wfhooks.NewEngine(d, "s1", "/tmp")
	allow, reason := eng.PreCompact(context.Background())
	if allow || reason != "not now" {
		t.Fatalf("PreCompact = %v %q", allow, reason)
	}
}

// AC-04 (property): normalization is a bijection over the event set.
func TestProptestAliasBijection(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 200; i++ {
		ev := wfhooks.AllEvents[rng.Intn(len(wfhooks.AllEvents))]
		var b strings.Builder
		for _, r := range string(ev) {
			switch rng.Intn(3) {
			case 0:
				if r >= 'A' && r <= 'Z' {
					b.WriteRune(r + 'a' - 'A')
				} else {
					b.WriteRune(r)
				}
			case 1:
				b.WriteRune(r)
			default:
				b.WriteRune(r)
				if rng.Intn(2) == 0 {
					b.WriteByte('_')
				}
			}
		}
		got, ok := wfhooks.ParseEvent(b.String())
		if !ok || got != ev {
			t.Fatalf("%q -> %q (%v), want %q", b.String(), got, ok, ev)
		}
	}
}

func BenchmarkDispatch(b *testing.B) {
	d := wfhooks.New([]wfhooks.Hook{{Event: wfhooks.PreToolUse, Command: "x"}})
	d.SetRunner(func(context.Context, wfhooks.Hook, []byte) (wfhooks.Result, error) {
		return wfhooks.Result{Decision: wfhooks.Allow}, nil
	})
	ev := &wfhooks.Event{Name: wfhooks.PreToolUse, ToolName: "write", ToolInput: json.RawMessage(`{}`)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Run(context.Background(), ev)
	}
}
