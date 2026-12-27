package wfapproval

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/mattn/go-isatty"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in approval policy plugin.
const PluginID wfcore.PluginID = "approval.policy"

// ScopeApprovalApprover is the Scope key carrying a per-session SessionApprover
// (issue 0809). Unlike SetFrontendHook it never crosses session boundaries.
const ScopeApprovalApprover wfcore.ScopeKey = "approval_approver"

// ApprovalRequest describes one tool action awaiting a human decision.
type ApprovalRequest struct {
	Ticket     uint64
	SessionID  string
	ToolName   string
	Kind       string
	Target     string
	ToolCallID string
}

// SessionApprover asks the session's own approver and blocks until an answer,
// cancellation or timeout. Returning an error or AnswerNo denies the action.
type SessionApprover func(ctx context.Context, req ApprovalRequest) (wfcore.Answer, error)

// frontendHook, when set for the duration of a run, lets an in-process
// frontend (e.g. `wf acp`) receive approval tickets without a tty
// (BF-0501-FRONTEND). The frontend calls answer(wfcore.AnswerYes/AnswerNo)
// once a human replies. Set through SetFrontendHook.
var (
	frontendMu   sync.Mutex
	frontendHook func(ticket uint64, kind, target string, answer func(wfcore.Answer))
)

// SetFrontendHook installs the approval frontend channel and returns a
// restore function. With a hook installed an interactive Ask policy opens a
// Broker (tickets) even without a tty, and each ApprovalRequested is routed
// to the hook instead of the stdin answerer.
func SetFrontendHook(h func(ticket uint64, kind, target string, answer func(wfcore.Answer))) func() {
	frontendMu.Lock()
	prev := frontendHook
	frontendHook = h
	frontendMu.Unlock()
	return func() {
		frontendMu.Lock()
		frontendHook = prev
		frontendMu.Unlock()
	}
}

func currentFrontendHook() func(uint64, string, string, func(wfcore.Answer)) {
	frontendMu.Lock()
	defer frontendMu.Unlock()
	return frontendHook
}

type approvalPlugin struct {
	policy    Policy
	guard     func(context.Context, wfcore.ToolCall, wfcore.Tool) error
	queue     chan uint64
	stdin     *os.File
	stderr    *os.File
	approver  SessionApprover
	sessionID string
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	stopped   bool
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&approvalPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &approvalPlugin{} },
	})
}

func (p *approvalPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindApprovalPolicy,
		Requires: []wfcore.PluginID{"tool.registry"}, ABI: wfcore.PluginABI,
	}
}

func (p *approvalPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	p.ctx, p.cancel = context.WithCancel(cx.Context())
	if v, ok := wfcore.ScopeValue[SessionApprover](cx.Context(), ScopeApprovalApprover); ok {
		p.approver = v
	}
	p.sessionID = wfcore.ScopeString(cx.Context(), wfcore.ScopeSessionID, "WF_SESSION_ID")
	var policy Policy
	if cfg.Mode == "yolo" {
		policy = Yolo{}
	} else {
		ask := &Ask{Allow: &cfg.Allow, HeadlessDefault: cfg.HeadlessDefault}
		if hasTTY() {
			ask.HasTTY = true
			ask.Broker = NewBroker()
			p.queue = make(chan uint64, 8)
			p.startStdinAnswerer(ask)
		} else if p.approver != nil || currentFrontendHook() != nil {
			// A frontend (wf acp) attached an approval channel: open tickets
			// even without a tty; the hook carries them to the human.
			ask.HasTTY = true
			ask.Broker = NewBroker()
		}
		policy = ask
	}
	p.policy = policy
	p.guard = Guard(policy, p.sinkFor(cx))
	if adder, ok := wfcore.Get[wfcore.ToolGuardAdder](cx); ok {
		adder.AddWriteGuard(p.guard)
	}
	wfcore.Provide[wfcore.ApprovalPolicy](cx, p)
	wfcore.Provide[Policy](cx, policy)
	if ask, ok := policy.(*Ask); ok && ask.Broker != nil {
		wfcore.Provide[*Broker](cx, ask.Broker)
	}
	return nil
}

func (p *approvalPlugin) Shutdown() {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	if p.cancel != nil {
		p.cancel()
	}
}

func (p *approvalPlugin) Decide(action *wfcore.Action) wfcore.Decision {
	return p.policy.Decide(action)
}

func (p *approvalPlugin) OnAnswer(ctx context.Context, ticket uint64, answer wfcore.Answer) error {
	return p.policy.OnAnswer(ctx, ticket, answer)
}

// sinkFor publishes capability events and feeds the stdin answerer.
func (p *approvalPlugin) sinkFor(cx *wfcore.PluginCtx) func(wfcore.CapabilityEvent) {
	bus, _ := wfcore.Get[*wfcore.EventBus](cx)
	return func(ev wfcore.CapabilityEvent) {
		if bus != nil {
			bus.PublishCapability(ev)
		}
		req, ok := ev.(wfcore.ApprovalRequested)
		if !ok {
			return
		}
		if p.queue != nil {
			select {
			case p.queue <- req.Ticket:
			default:
				// A full queue means nobody is reading prompts; the guard will
				// time out on the ticket rather than hang forever.
			}
			return
		}
		if p.approver != nil {
			ticket := req.Ticket
			go func() {
				// An approver returning an error or empty answer must still
				// resolve the ticket as AnswerNo so the guard never hangs.
				ans := wfcore.AnswerNo
				if got, err := p.approver(p.ctx, ApprovalRequest{
					Ticket: ticket, SessionID: p.sessionID, Kind: req.Kind,
					Target: req.Target, ToolCallID: req.ToolCallID,
				}); err == nil && got != "" {
					ans = got
				}
				_ = p.OnAnswer(context.Background(), ticket, ans)
			}()
			return
		}
		if hook := currentFrontendHook(); hook != nil {
			ticket := req.Ticket
			hook(ticket, req.Kind, req.Target, func(a wfcore.Answer) {
				_ = p.OnAnswer(context.Background(), ticket, a)
			})
		}
	}
}

func (p *approvalPlugin) startStdinAnswerer(ask *Ask) {
	in := p.stdin
	if in == nil {
		in = os.Stdin
	}
	out := p.stderr
	if out == nil {
		out = os.Stderr
	}
	queue := p.queue
	go func() {
		sc := bufio.NewScanner(in)
		for ticket := range queue {
			fmt.Fprint(out, "wf: approve? [y/n] ")
			answer := wfcore.AnswerNo
			if sc.Scan() {
				switch strings.ToLower(strings.TrimSpace(sc.Text())) {
				case "y", "yes":
					answer = wfcore.AnswerYes
				}
			}
			_ = ask.OnAnswer(context.Background(), ticket, answer)
		}
	}()
}

// hasTTY reports whether an interactive approver can exist. WF_APPROVAL_TTY
// forces the answer for tests and for a frontend that owns the terminal.
func hasTTY() bool {
	switch os.Getenv("WF_APPROVAL_TTY") {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	return isatty.IsTerminal(os.Stdin.Fd())
}
