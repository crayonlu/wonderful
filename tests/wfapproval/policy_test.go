package wfapproval_test

import (
	"context"
	"encoding/json"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfapproval"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// AC-01: deny > ask > allow for every pair.
func TestDecisionRankDenyOverAskOverAllow(t *testing.T) {
	allow := wfcore.Decision{Kind: wfcore.DecisionAllow}
	ask := wfcore.Decision{Kind: wfcore.DecisionAsk}
	deny := wfcore.Decision{Kind: wfcore.DecisionDeny}
	cases := []struct{ a, b, want wfcore.Decision }{
		{allow, ask, ask}, {ask, allow, ask},
		{allow, deny, deny}, {deny, allow, deny},
		{ask, deny, deny}, {deny, ask, deny},
		{allow, allow, allow}, {deny, deny, deny},
	}
	for _, c := range cases {
		if got := wfapproval.Strictest(c.a, c.b); got.Kind != c.want.Kind {
			t.Fatalf("Strictest(%s,%s) = %s, want %s", c.a.Kind, c.b.Kind, got.Kind, c.want.Kind)
		}
	}
}

// AC-01 (property): combining is associative and always the strictest.
func TestProptestCombineIsAssociativeAndStrictest(t *testing.T) {
	kinds := []wfcore.DecisionKind{wfcore.DecisionAllow, wfcore.DecisionAsk, wfcore.DecisionDeny}
	rng := rand.New(rand.NewSource(5))
	for i := 0; i < 500; i++ {
		a := wfcore.Decision{Kind: kinds[rng.Intn(3)]}
		b := wfcore.Decision{Kind: kinds[rng.Intn(3)]}
		c := wfcore.Decision{Kind: kinds[rng.Intn(3)]}
		left := wfapproval.Combine([]wfcore.Decision{wfapproval.Strictest(a, b), c})
		right := wfapproval.Combine([]wfcore.Decision{a, wfapproval.Strictest(b, c)})
		if left.Kind != right.Kind {
			t.Fatalf("not associative: %s vs %s", left.Kind, right.Kind)
		}
		// The fold must be at least as strict as any input.
		all := wfapproval.Combine([]wfcore.Decision{a, b, c})
		for _, d := range []wfcore.Decision{a, b, c} {
			if rankOf(all.Kind) < rankOf(d.Kind) {
				t.Fatalf("fold lost strictness: %s < %s", all.Kind, d.Kind)
			}
		}
	}
}

func rankOf(k wfcore.DecisionKind) int {
	switch k {
	case wfcore.DecisionDeny:
		return 2
	case wfcore.DecisionAsk:
		return 1
	default:
		return 0
	}
}

// AC-03: a headless policy is a pure function and denies with WF6002.
func TestHeadlessDefaultDenyPureFunction(t *testing.T) {
	p := &wfapproval.Ask{HeadlessDefault: "deny"}
	act := &wfcore.Action{Kind: wfcore.ActionFsWrite, Target: "/tmp/x", ToolName: "write"}
	first := p.Decide(act)
	second := p.Decide(act)
	if first != second {
		t.Fatalf("decide is not pure: %+v vs %+v", first, second)
	}
	if first.Kind != wfcore.DecisionDeny || first.Code != wfcore.WF6002 {
		t.Fatalf("decision = %+v, want deny/WF6002", first)
	}
}

func TestAllowlistMatches(t *testing.T) {
	a := &wfapproval.Allowlist{
		Tools:    []string{"todo"},
		Paths:    []string{"/tmp/scratch/**"},
		Commands: []string{"git status"},
	}
	if !a.Matches(wfcore.Action{Kind: wfcore.ActionFsWrite, Target: "/tmp/scratch/a/b.txt", ToolName: "write"}) {
		t.Fatal("path glob did not match")
	}
	if !a.Matches(wfcore.Action{Kind: wfcore.ActionShellRun, Target: "git status", ToolName: "run_shell"}) {
		t.Fatal("command did not match")
	}
	if a.Matches(wfcore.Action{Kind: wfcore.ActionFsWrite, Target: "/etc/passwd", ToolName: "write"}) {
		t.Fatal("unlisted path matched")
	}
	if !a.Matches(wfcore.Action{Kind: wfcore.ActionFsWrite, Target: "/etc/x", ToolName: "todo"}) {
		t.Fatal("tool allowlist did not match")
	}
}

// AC-04: tickets are strictly increasing and a closed slot reports WF6003.
func TestTicketMonotonic(t *testing.T) {
	b := wfapproval.NewBroker()
	var last uint64
	for i := 0; i < 5; i++ {
		ticket, _ := b.Open()
		if ticket <= last {
			t.Fatalf("ticket %d after %d", ticket, last)
		}
		last = ticket
	}
	ask := &wfapproval.Ask{Broker: b}
	if err := ask.OnAnswer(context.Background(), 999, wfcore.AnswerYes); wfcore.CodeOf(err) != wfcore.WF6003 {
		t.Fatalf("unknown ticket error = %v, want WF6003", err)
	}
}

// fakeTool records whether it ran.
type fakeTool struct {
	ro     bool
	called *atomic.Int32
}

func (f fakeTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"},"command":{"type":"string"}}}`)
}
func (f fakeTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelUnsafe }
func (f fakeTool) RequiresCapability() wfcore.CapabilityMask            { return 0 }
func (f fakeTool) IsReadOnly() bool                                     { return f.ro }
func (f fakeTool) RequiresUserInteraction() bool                        { return false }
func (f fakeTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	f.called.Add(1)
	return &wfcore.ToolResult{Content: "ok"}, nil
}

type eventLog struct {
	mu  sync.Mutex
	evs []wfcore.CapabilityEvent
}

func (l *eventLog) add(ev wfcore.CapabilityEvent) {
	l.mu.Lock()
	l.evs = append(l.evs, ev)
	l.mu.Unlock()
}

func (l *eventLog) waitTicket(t *testing.T) uint64 {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		for _, ev := range l.evs {
			if req, ok := ev.(wfcore.ApprovalRequested); ok {
				l.mu.Unlock()
				return req.Ticket
			}
		}
		l.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no ApprovalRequested event")
	return 0
}

// AC-01/AC-02: an ask blocks the tool until yes; the tool never runs before.
func TestConformanceAskBlocksUntilYes(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	ask := &wfapproval.Ask{HasTTY: true, Broker: wfapproval.NewBroker()}
	log := &eventLog{}
	reg.AddWriteGuard(wfapproval.Guard(ask, log.add))
	var called atomic.Int32
	if err := reg.Register("write", fakeTool{called: &called}); err != nil {
		t.Fatal(err)
	}
	type result struct{ res []wfcore.ToolResult }
	done := make(chan result, 1)
	go func() {
		res, _ := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
			{ID: "c1", Name: "write", Args: json.RawMessage(`{"path":"/tmp/x","content":"y"}`)},
		})
		done <- result{res}
	}()
	ticket := log.waitTicket(t)
	if got := called.Load(); got != 0 {
		t.Fatalf("tool ran %d times before the answer", got)
	}
	if err := ask.OnAnswer(context.Background(), ticket, wfcore.AnswerYes); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if len(r.res) != 1 || r.res[0].IsError {
			t.Fatalf("result = %+v", r.res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("guard did not return after yes")
	}
	if got := called.Load(); got != 1 {
		t.Fatalf("tool ran %d times, want 1", got)
	}
}

// AC-02: a no answer yields an is_error ToolResult and the tool never runs.
func TestConformanceDenyClosesToolResult(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	ask := &wfapproval.Ask{HasTTY: true, Broker: wfapproval.NewBroker()}
	log := &eventLog{}
	reg.AddWriteGuard(wfapproval.Guard(ask, log.add))
	var called atomic.Int32
	if err := reg.Register("write", fakeTool{called: &called}); err != nil {
		t.Fatal(err)
	}
	done := make(chan []wfcore.ToolResult, 1)
	go func() {
		res, _ := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
			{ID: "c1", Name: "write", Args: json.RawMessage(`{"path":"/tmp/x","content":"y"}`)},
		})
		done <- res
	}()
	ticket := log.waitTicket(t)
	if err := ask.OnAnswer(context.Background(), ticket, wfcore.AnswerNo); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if len(res) != 1 || !res[0].IsError {
		t.Fatalf("result = %+v", res)
	}
	if called.Load() != 0 {
		t.Fatal("tool ran despite a no")
	}
}

// AC-02: a closed channel fails closed with WF6003 instead of hanging.
func TestApprovalChannelDropsBeforeAnswer(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	broker := wfapproval.NewBroker()
	ask := &wfapproval.Ask{HasTTY: true, Broker: broker}
	log := &eventLog{}
	reg.AddWriteGuard(wfapproval.Guard(ask, log.add))
	var called atomic.Int32
	if err := reg.Register("write", fakeTool{called: &called}); err != nil {
		t.Fatal(err)
	}
	done := make(chan []wfcore.ToolResult, 1)
	go func() {
		res, _ := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
			{ID: "c1", Name: "write", Args: json.RawMessage(`{"path":"/tmp/x","content":"y"}`)},
		})
		done <- res
	}()
	ticket := log.waitTicket(t)
	broker.Close(ticket)
	res := <-done
	if len(res) != 1 || !res[0].IsError {
		t.Fatalf("result = %+v", res)
	}
	if called.Load() != 0 {
		t.Fatal("tool ran after the channel closed")
	}
	if !strings.Contains(res[0].Content, "WF6003") {
		t.Fatalf("content = %q", res[0].Content)
	}
}

// AC-03: headless deny rejects write/edit/shell without an allowlist.
func TestHeadlessDeniesWriteEditShell(t *testing.T) {
	for _, name := range []string{"write", "edit", "run_shell"} {
		reg := wftool.New(wftool.Options{})
		ask := &wfapproval.Ask{HeadlessDefault: "deny"}
		reg.AddWriteGuard(wfapproval.Guard(ask, nil))
		var called atomic.Int32
		if err := reg.Register(name, fakeTool{called: &called}); err != nil {
			t.Fatal(err)
		}
		args := json.RawMessage(`{"path":"/tmp/x","content":"y"}`)
		if name == "run_shell" {
			args = json.RawMessage(`{"command":"echo hi"}`)
		}
		res, _ := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: name, Args: args}})
		if len(res) != 1 || !res[0].IsError {
			t.Fatalf("%s: result = %+v", name, res)
		}
		if !strings.Contains(res[0].Content, "WF6002") {
			t.Fatalf("%s: content = %q", name, res[0].Content)
		}
		if called.Load() != 0 {
			t.Fatalf("%s executed headless without an allowlist", name)
		}
	}
}

// AC-03: an allowlist match runs without asking.
func TestHeadlessAllowlistExecutes(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	ask := &wfapproval.Ask{HeadlessDefault: "deny",
		Allow: &wfapproval.Allowlist{Paths: []string{"/tmp/scratch/**"}}}
	reg.AddWriteGuard(wfapproval.Guard(ask, nil))
	var called atomic.Int32
	if err := reg.Register("write", fakeTool{called: &called}); err != nil {
		t.Fatal(err)
	}
	res, _ := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "write", Args: json.RawMessage(`{"path":"/tmp/scratch/a.txt","content":"y"}`)},
	})
	if len(res) != 1 || res[0].IsError {
		t.Fatalf("result = %+v", res)
	}
	if called.Load() != 1 {
		t.Fatal("allowlisted write did not run")
	}
}

// AC-04: each decision lands exactly one terminal event; ask tickets increase.
func TestApprovalEventsPairWithToolCalls(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	ask := &wfapproval.Ask{HasTTY: true, Broker: wfapproval.NewBroker()}
	log := &eventLog{}
	reg.AddWriteGuard(wfapproval.Guard(ask, log.add))
	var called atomic.Int32
	if err := reg.Register("write", fakeTool{called: &called}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		go func() {
			_, _ = reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
				{ID: "c1", Name: "write", Args: json.RawMessage(`{"path":"/tmp/x","content":"y"}`)},
			})
		}()
	}
	// Answer each ticket as it appears.
	answered := 0
	deadline := time.Now().Add(3 * time.Second)
	for answered < 3 && time.Now().Before(deadline) {
		log.mu.Lock()
		var pending []uint64
		for _, ev := range log.evs {
			if req, ok := ev.(wfcore.ApprovalRequested); ok {
				pending = append(pending, req.Ticket)
			}
		}
		log.mu.Unlock()
		for _, ticket := range pending {
			if ask.OnAnswer(context.Background(), ticket, wfcore.AnswerYes) == nil {
				answered++
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	resolved := 0
	var lastTicket uint64
	for _, ev := range log.evs {
		if _, ok := ev.(wfcore.ApprovalResolved); ok {
			resolved++
		}
		if req, ok := ev.(wfcore.ApprovalRequested); ok {
			if req.Ticket <= lastTicket {
				t.Fatalf("ticket not increasing: %d after %d", req.Ticket, lastTicket)
			}
			lastTicket = req.Ticket
		}
	}
	if resolved != answered {
		t.Fatalf("resolved events = %d, answered = %d", resolved, answered)
	}
}

func BenchmarkDecide(b *testing.B) {
	p := &wfapproval.Ask{HeadlessDefault: "deny"}
	act := &wfcore.Action{Kind: wfcore.ActionFsWrite, Target: "/tmp/x", ToolName: "write"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if d := p.Decide(act); d.Kind != wfcore.DecisionDeny {
			b.Fatal(d.Kind)
		}
	}
}
