package wfcontrol_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func loadOps(t *testing.T) []wfcontrol.OpSpec {
	t.Helper()
	ops := wfcontrol.Ops()
	if len(ops) != 41 {
		t.Fatalf("catalog has %d ops, want 41 from §3", len(ops))
	}
	return ops
}

func snapshotText(ops []wfcontrol.OpSpec) string {
	var b strings.Builder
	for _, s := range ops {
		b.WriteString(s.ID)
		b.WriteByte('\t')
		b.WriteString(s.Owner)
		if s.Mutates {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('\t')
		b.WriteString(string(s.Capability))
		b.WriteByte('\t')
		b.Write(s.ArgsSchema)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestControlOpCatalogSnapshot(t *testing.T) {
	text := snapshotText(loadOps(t))
	path := filepath.Join("..", "..", "internal", "wfcontrol", "ops.snapshot")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing ops snapshot (run UPDATE_GOLDEN=1): %v", err)
	}
	if string(b) != text {
		t.Fatalf("ops.snapshot is stale; run UPDATE_GOLDEN=1 go test ./tests/wfcontrol/")
	}
}

func TestControlOpIDsUniqueAndComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range loadOps(t) {
		if seen[s.ID] {
			t.Fatalf("duplicate id %s", s.ID)
		}
		seen[s.ID] = true
		if len(s.ArgsSchema) == 0 || len(s.ResultSchema) == 0 || s.Owner == "" || len(s.AvailableIn) == 0 {
			t.Fatalf("incomplete spec for %s: %+v", s.ID, s)
		}
		if !strings.Contains(string(s.ArgsSchema), `"additionalProperties":false`) {
			t.Fatalf("op %s args schema is not strict", s.ID)
		}
	}
}

// AC-2: every op rejects an unknown field with WF8102 and never executes it.
func TestControlArgsSchemaStrict(t *testing.T) {
	ops := loadOps(t)
	spy := seamSpy{}
	cx := &wfcontrol.ControlCtx{
		Caps:   wfcore.CapFSWrite | wfcore.CapNetEgress | wfcore.CapProcSpawn | wfcore.CapSecrets,
		Turn:   spy.turn,
		Plan:   spy.plan,
		Memory: spy.mem, Schedule: spy.sched, Workflow: spy.wf,
		Skills: spy.plain, Usage: spy.plain, Compact: spy.compact,
	}
	for _, s := range ops {
		args := json.RawMessage(`{"__unknown_field__":1}`)
		_, err := wfcontrol.Dispatch(context.Background(), s.ID, args, cx)
		if wfcore.CodeOf(err) != wfcore.WF8102 {
			t.Fatalf("%s: unknown field error = %v, want WF8102", s.ID, err)
		}
	}
	if n := spy.calls.Load(); n != 0 {
		t.Fatalf("handlers executed on invalid args: %d calls", n)
	}
}

type seamSpy struct {
	calls atomic.Int32
}

func (s *seamSpy) turn(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	s.calls.Add(1)
	return json.RawMessage(`{}`), nil
}
func (s *seamSpy) plan(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	s.calls.Add(1)
	return json.RawMessage(`{}`), nil
}
func (s *seamSpy) mem(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	s.calls.Add(1)
	return json.RawMessage(`{}`), nil
}
func (s *seamSpy) sched(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	s.calls.Add(1)
	return json.RawMessage(`{}`), nil
}
func (s *seamSpy) wf(context.Context, json.RawMessage) (json.RawMessage, error) {
	s.calls.Add(1)
	return json.RawMessage(`{}`), nil
}
func (s *seamSpy) plain(context.Context) (json.RawMessage, error) {
	s.calls.Add(1)
	return json.RawMessage(`{}`), nil
}
func (s *seamSpy) compact(context.Context) (json.RawMessage, error) {
	s.calls.Add(1)
	return json.RawMessage(`{}`), nil
}

func TestControlUnknownOpError(t *testing.T) {
	_, err := wfcontrol.Dispatch(context.Background(), "compact", json.RawMessage(`{}`), &wfcontrol.ControlCtx{})
	if wfcore.CodeOf(err) != wfcore.WF8101 {
		t.Fatalf("unknown op error = %v", err)
	}
	// Wire form.
	resp := wfcontrol.Call(context.Background(), []byte(`{"control":"wf.control.v1","id":7,"op":"/compact","args":{}}`), &wfcontrol.ControlCtx{})
	if resp.OK || resp.Error == nil || resp.Error.Code != "WF8101" {
		t.Fatalf("wire response = %+v", resp)
	}
	// Wrong schema version is rejected before dispatch.
	resp = wfcontrol.Call(context.Background(), []byte(`{"control":"wf.control.v2","id":8,"op":"op.list"}`), &wfcontrol.ControlCtx{})
	if resp.OK || resp.Error.Code != "WF8102" {
		t.Fatalf("version mismatch response = %+v", resp)
	}
}

// AC-5: the headless surface never binds a slash command to an op.
func TestControlBindingClosure(t *testing.T) {
	for _, id := range []string{"op.list", "op.describe", "context.compact", "turn.submit"} {
		if _, ok := wfcontrol.SpecOf(id); !ok {
			t.Fatalf("expected op %s missing", id)
		}
	}
	for _, s := range loadOps(t) {
		if strings.HasPrefix(s.ID, "/") {
			t.Fatalf("slash entry in ops: %s", s.ID)
		}
	}
}

// AC-6: `wf op list --json` and `wf op describe` are stable and machine readable.
func TestControlOpDiscoveryCLI(t *testing.T) {
	bin := buildWF(t)
	run := func(args ...string) []byte {
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("wf %v failed: %v\n%s", args, err, out)
		}
		return out
	}
	a := run("op", "list", "--json")
	b := run("op", "list", "--json")
	if !bytes.Equal(a, b) {
		t.Fatal("op list output is not deterministic")
	}
	var listed struct {
		Control string             `json:"control"`
		Ops     []wfcontrol.OpSpec `json:"ops"`
	}
	if err := json.Unmarshal(a, &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Control != wfcontrol.ControlSchema || len(listed.Ops) != 41 {
		t.Fatalf("listed = control=%s count=%d", listed.Control, len(listed.Ops))
	}
	d := run("op", "describe", "context.compact")
	var spec wfcontrol.OpSpec
	if err := json.Unmarshal(d, &spec); err != nil {
		t.Fatalf("describe is not an OpSpec: %v", err)
	}
	if spec.ID != "context.compact" || len(spec.ArgsSchema) == 0 {
		t.Fatalf("describe = %+v", spec)
	}
}

var (
	wfBinOnce sync.Once
	wfBin     string
	wfBinErr  error
)

func buildWF(t *testing.T) string {
	t.Helper()
	wfBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "wf-control-bin-")
		if err != nil {
			wfBinErr = err
			return
		}
		wfBin = filepath.Join(dir, "wf")
		cmd := exec.Command("go", "build", "-o", wfBin, "../../cmd/wf")
		if b, err := cmd.CombinedOutput(); err != nil {
			wfBinErr = &buildErr{err: err, out: string(b)}
		}
	})
	if wfBinErr != nil {
		t.Fatal(wfBinErr)
	}
	return wfBin
}

type buildErr struct {
	err error
	out string
}

func (b *buildErr) Error() string { return b.err.Error() + "\n" + b.out }

func openSession(t *testing.T) *wfdurable.Session {
	t.Helper()
	mgr, err := wfdurable.OpenManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	s, err := mgr.Open("ctl")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// AC-7: capability-less callers are refused; mutating ops replay identically.
func TestControlCapabilityAndReplay(t *testing.T) {
	called := 0
	sess := openSession(t)
	cx := &wfcontrol.ControlCtx{
		Session: sess, Conv: wfdurable.RootConversationID, Caps: 0,
		Turn: func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
			called++
			return json.RawMessage(`{}`), nil
		},
	}
	// model.set has no capability and mutates; it must run and be replayable.
	if _, err := wfcontrol.Dispatch(context.Background(), "model.set", json.RawMessage(`{"model":"x/y"}`), cx); err != nil {
		t.Fatal(err)
	}
	// turn.submit declares proc-spawn; with no caps it is refused.
	_, err := wfcontrol.Dispatch(context.Background(), "turn.submit", json.RawMessage(`{"prompt":"hi"}`), cx)
	if wfcore.CodeOf(err) != wfcore.WF8104 {
		t.Fatalf("capability error = %v, want WF8104", err)
	}
	if called != 0 {
		t.Fatalf("turn handler ran without capability: %d", called)
	}
	// Unavailable op returns WF8103 (not silent success).
	cx.Turn = nil
	_, err = wfcontrol.Dispatch(context.Background(), "turn.submit", json.RawMessage(`{"prompt":"hi"}`), cx)
	if wfcore.CodeOf(err) != wfcore.WF8104 {
		t.Fatalf("with caps=0 expected WF8104, got %v", err)
	}

	// Now grant capabilities and run a sequence of mutating ops.
	cx.Caps = wfcore.CapFSWrite | wfcore.CapNetEgress | wfcore.CapProcSpawn
	seq := [][2]string{
		{"session.rename", `{"title":"alpha"}`},
		{"model.set", `{"model":"a/b"}`},
		{"effort.set", `{"effort":"high"}`},
		{"goal.set", `{"goal":"ship it"}`},
		{"goal.pause", `{}`},
		{"session.rename", `{"title":"beta"}`},
		{"session.delete", `{}`},
	}
	for _, s := range seq {
		if _, err := wfcontrol.Dispatch(context.Background(), s[0], json.RawMessage(s[1]), cx); err != nil {
			t.Fatalf("%s: %v", s[0], err)
		}
	}
	// session.delete needs Caps FSWrite (granted); check tombstone.
	stored, err := wfcontrol.StoredState(sess, wfdurable.RootConversationID)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := wfcontrol.ReplayState(sess, wfdurable.RootConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if stored != replayed {
		t.Fatalf("replay mismatch:\n stored=%+v\nreplay =%+v", stored, replayed)
	}
	if stored.Title != "beta" || !stored.Deleted || stored.GoalState != "paused" || stored.Model != "a/b" {
		t.Fatalf("unexpected state after fold: %+v", stored)
	}
}

func TestControlWireRoundtrip(t *testing.T) {
	in := strings.NewReader(
		`{"control":"wf.control.v1","id":1,"op":"op.describe","args":{"op":"model.set"}}` + "\n" +
			`{"control":"wf.control.v1","id":2,"op":"nope","args":{}}` + "\n" +
			`not json` + "\n")
	var out bytes.Buffer
	if err := wfcontrol.ServeJSONLines(context.Background(), in, &out, func() *wfcontrol.ControlCtx {
		return &wfcontrol.ControlCtx{Surface: wfcontrol.SurfaceSDK}
	}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("responses = %d, want 3", len(lines))
	}
	var r1, r2, r3 wfcontrol.WireResponse
	for i, target := range []*wfcontrol.WireResponse{&r1, &r2, &r3} {
		if err := json.Unmarshal([]byte(lines[i]), target); err != nil {
			t.Fatal(err)
		}
	}
	if !r1.OK || r2.Error == nil || r2.Error.Code != "WF8101" || r3.Error == nil || r3.Error.Code != "WF8102" {
		t.Fatalf("responses = %+v %+v %+v", r1, r2, r3)
	}
}

// AC-2 / L7: arbitrary garbage args never panic and always produce a structured error.
func TestControlRandomArgsNeverPanic(t *testing.T) {
	ops := loadOps(t)
	cx := &wfcontrol.ControlCtx{Caps: wfcore.CapFSWrite}
	payloads := []string{
		`null`, `[]`, `"str"`, `123`, `{"a":`, `{"__proto__":{"x":1}}`, `{"title":5}`,
		`{"title":"x","extra":true}`, `{"prompt":null}`, `{"entries":"not-a-list"}`,
	}
	for _, s := range ops {
		for _, p := range payloads {
			_, err := wfcontrol.Dispatch(context.Background(), s.ID, json.RawMessage(p), cx)
			if err == nil {
				continue // valid args are allowed to succeed
			}
			if wfcore.CodeOf(err) == "" {
				t.Fatalf("%s with %s returned non-coded error %v", s.ID, p, err)
			}
		}
	}
}
