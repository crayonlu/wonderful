// Package wfsubagent is the in-process subagent runtime (issue 0401): quota
// admission, paired lifecycle events, worktree isolation, and timeout/budget
// settlement.
package wfsubagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftask"
)

// Kind selects default tool/read-only behaviour.
type Kind string

const (
	KindExplore Kind = "explore"
	KindPlan    Kind = "plan"
	KindGeneral Kind = "general"
)

// ReadOnly reports whether a kind defaults to read-only tools.
func (k Kind) ReadOnly() bool { return k == KindExplore || k == KindPlan }

// Backend selects where a subagent runs.
type Backend string

const (
	BackendInProc Backend = "inproc"
	BackendACP    Backend = "acp"
	BackendSDK    Backend = "sdk"
)

// StopReason is how a subagent settled.
type StopReason string

const (
	StopCompleted StopReason = "completed"
	StopAborted   StopReason = "aborted"
	StopError     StopReason = "error"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
)

// Result is one subagent result.
type Result struct {
	Output     string
	StopReason StopReason
	Usage      int
}

// Runner executes one subagent.
type Runner interface {
	Run(ctx context.Context, req SpawnReq) (Result, error)
}

// FuncRunner adapts a function.
type FuncRunner func(ctx context.Context, req SpawnReq) (Result, error)

// Run implements Runner.
func (f FuncRunner) Run(ctx context.Context, req SpawnReq) (Result, error) { return f(ctx, req) }

// SpawnReq is one spawn request.
type SpawnReq struct {
	Kind     Kind
	Prompt   string
	Parent   string
	Name     string
	Worktree bool
	// Cwd is set by the runtime to the per-spawn worktree directory when
	// Worktree is true; a Runner must honor it so child writes stay isolated
	// from the parent workspace. Empty means inherit the parent's cwd.
	Cwd       string
	MaxTokens int
	Timeout   time.Duration
	Backend   Backend
	Depth     int
	// External selects an external CLI subagent: "claude", "codex" or "grok".
	// Empty runs the in-process runner.
	External string
}

// Event is a SubagentStart or SubagentStop lifecycle event.
type Event struct {
	Type       string // "start" | "stop"
	ID         string
	Parent     string
	Kind       Kind
	Backend    Backend
	Name       string
	StopReason StopReason
}

// Info is the list view of a subagent.
type Info struct {
	ID       string
	Parent   string
	Kind     Kind
	Backend  Backend
	Name     string
	Worktree string
	Depth    int
	Done     bool
	Result   Result
}

type activation struct {
	info   Info
	cancel context.CancelFunc
	done   chan struct{}
	result Result
	taskID string
}

// Options bounds the runtime.
type Options struct {
	GlobalMax    int
	PerParentMax int
	MaxDepth     int
	Runner       Runner
	Sink         func(Event)
	Tasks        *wftask.Manager
	Conversation wfdurable.ConversationID
}

// Runtime is the in-process subagent runtime.
type Runtime struct {
	opts    Options
	extraMu sync.RWMutex
	extra   []func(Event)

	mu     sync.Mutex
	active int
	perPar map[string]int
	names  map[string]bool // parent|name
	acts   map[string]*activation
}

// New builds a Runtime.
func New(opts Options) *Runtime {
	if opts.GlobalMax <= 0 {
		opts.GlobalMax = 8
	}
	if opts.PerParentMax <= 0 {
		opts.PerParentMax = 4
	}
	return &Runtime{opts: opts, perPar: map[string]int{}, names: map[string]bool{}, acts: map[string]*activation{}}
}

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Spawn admits and starts one subagent. Capacity rejection is immediate (no queue).
func (r *Runtime) Spawn(ctx context.Context, req SpawnReq) (string, error) {
	if req.Backend == "" {
		req.Backend = BackendInProc
	}
	if req.Kind == "" {
		req.Kind = KindGeneral
	}
	if req.Depth > r.opts.MaxDepth {
		return "", wfErr(wfcore.WF5105, "depth_exceeded", fmt.Sprintf("depth %d > max %d", req.Depth, r.opts.MaxDepth))
	}
	if r.opts.Conversation == 0 {
		r.opts.Conversation = wfdurable.RootConversationID
	}
	if req.Name != "" {
		if !nameRe.MatchString(req.Name) || req.Name == "lead" {
			return "", wfErr(wfcore.WF5101, "invalid_name", req.Name)
		}
	}
	r.mu.Lock()
	active, parentCount := r.active, r.perPar[req.Parent]
	if active >= r.opts.GlobalMax || parentCount >= r.opts.PerParentMax {
		r.mu.Unlock()
		return "", wfErr(wfcore.WF5102, "capacity_exceeded",
			fmt.Sprintf("active=%d global=%d parent=%d", active, r.opts.GlobalMax, parentCount))
	}
	if req.Name != "" {
		key := req.Parent + "|" + req.Name
		if r.names[key] {
			r.mu.Unlock()
			return "", wfErr(wfcore.WF5103, "duplicate_name", req.Name)
		}
		r.names[key] = true
	}
	id := newID()
	act := &activation{info: Info{ID: id, Parent: req.Parent, Kind: req.Kind, Backend: req.Backend, Name: req.Name, Depth: req.Depth}, done: make(chan struct{})}
	if r.opts.Tasks != nil {
		act.taskID, _ = r.opts.Tasks.Create(r.opts.Conversation, req.Parent, r.opts.Conversation, wftask.KindSubagent, "spawn")
	}
	if req.Worktree {
		dir, err := os.MkdirTemp("", "wf-subagent-*")
		if err != nil {
			r.mu.Unlock()
			return "", err
		}
		act.info.Worktree = dir
	}
	r.acts[id] = act
	r.active++
	r.perPar[req.Parent]++
	r.mu.Unlock()

	r.notify(Event{Type: "start", ID: id, Parent: req.Parent, Kind: req.Kind, Backend: req.Backend, Name: req.Name})
	runCtx, cancel := context.WithCancel(ctx)
	if req.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
	}
	act.cancel = cancel
	go r.run(runCtx, act, req)
	return id, nil
}

func (r *Runtime) run(ctx context.Context, act *activation, req SpawnReq) {
	defer act.cancel()
	var res Result
	// Bookkeeping runs in a defer so a panicking runner (external CLI, nested
	// engine) cannot leak a quota slot and wedge every later spawn.
	defer func() {
		if p := recover(); p != nil {
			res = Result{StopReason: StopError, Output: fmt.Sprintf("subagent panic: %v", p)}
		}
		r.finish(act, req, res)
		close(act.done)
	}()

	runner := r.runner()
	if runner == nil {
		res = Result{StopReason: StopError, Output: "no subagent runner configured"}
		return
	}
	if act.info.Worktree != "" {
		req.Cwd = act.info.Worktree
	}
	got, err := runner.Run(ctx, req)
	res = got
	if err != nil {
		// Only a failed run is judged by the context: a runner that finished
		// successfully may legitimately outlive the call that spawned it.
		if ctx.Err() == context.DeadlineExceeded || ctx.Err() == context.Canceled {
			res.StopReason = StopAborted
		} else {
			res.StopReason = StopError
		}
	} else if req.MaxTokens > 0 && res.Usage >= req.MaxTokens {
		res.StopReason = StopMaxTokens
	} else if res.StopReason == "" {
		res.StopReason = StopCompleted
	}
}

// finish publishes the outcome and releases the slot.
func (r *Runtime) finish(act *activation, req SpawnReq, res Result) {
	r.mu.Lock()
	act.result = res
	act.info.Done = true
	act.info.Result = res
	r.active--
	r.perPar[req.Parent]--
	if r.perPar[req.Parent] == 0 {
		delete(r.perPar, req.Parent)
	}
	if act.info.Worktree != "" {
		_ = os.RemoveAll(act.info.Worktree)
	}
	r.mu.Unlock()

	r.notify(Event{Type: "stop", ID: act.info.ID, Parent: req.Parent, Kind: req.Kind, Backend: req.Backend, Name: req.Name, StopReason: res.StopReason})
	if r.opts.Tasks != nil && act.taskID != "" {
		if res.StopReason == StopCompleted || res.StopReason == StopMaxTokens {
			_ = r.opts.Tasks.Complete(act.taskID)
		} else {
			_ = r.opts.Tasks.Fail(act.taskID, string(res.StopReason))
		}
	}
}

// SetRunner installs the runner after construction, so a host can bind a nested
// headless run without the subagent package importing the runner.
func (r *Runtime) SetRunner(runner Runner) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts.Runner = runner
}

// SetSink installs the SubagentStart/SubagentStop observer after construction
// (the host binds it to the hooks engine, BF-0601-EVENTS).
func (r *Runtime) SetSink(sink func(Event)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts.Sink = sink
}

func (r *Runtime) sink() func(Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opts.Sink
}

// AddSink registers an additional SubagentStart/SubagentStop observer without
// replacing the primary sink (so hooks and the server can both observe).
func (r *Runtime) AddSink(sink func(Event)) {
	if sink == nil {
		return
	}
	r.extraMu.Lock()
	defer r.extraMu.Unlock()
	r.extra = append(r.extra, sink)
}

func (r *Runtime) notify(ev Event) {
	if sink := r.sink(); sink != nil {
		sink(ev)
	}
	r.extraMu.RLock()
	extra := append([]func(Event){}, r.extra...)
	r.extraMu.RUnlock()
	for _, fn := range extra {
		fn(ev)
	}
}

func (r *Runtime) runner() Runner {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opts.Runner
}

// Wait blocks until all ids settle (or ctx fires) and returns their results.
func (r *Runtime) Wait(ctx context.Context, ids ...string) ([]Result, error) {
	r.mu.Lock()
	acts := make([]*activation, 0, len(ids))
	for _, id := range ids {
		a := r.acts[id]
		if a == nil {
			r.mu.Unlock()
			return nil, wfErr(wfcore.WF5104, "unknown_subagent", id)
		}
		acts = append(acts, a)
	}
	r.mu.Unlock()
	for _, a := range acts {
		select {
		case <-a.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	out := make([]Result, len(acts))
	for i, a := range acts {
		out[i] = a.result
	}
	return out, nil
}

// Send posts a follow-up. External backends are not continuable (WF5106).
func (r *Runtime) Send(ctx context.Context, id, msg string) error {
	r.mu.Lock()
	a := r.acts[id]
	r.mu.Unlock()
	if a == nil {
		return wfErr(wfcore.WF5104, "unknown_subagent", id)
	}
	if a.info.Backend != BackendInProc {
		return wfErr(wfcore.WF5106, "not_continuable", string(a.info.Backend))
	}
	return nil
}

// Stop cancels a running subagent.
func (r *Runtime) Stop(id string) error {
	r.mu.Lock()
	a := r.acts[id]
	r.mu.Unlock()
	if a == nil {
		return wfErr(wfcore.WF5104, "unknown_subagent", id)
	}
	a.cancel()
	return nil
}

// List returns all subagents.
func (r *Runtime) List() []Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Info, 0, len(r.acts))
	for _, a := range r.acts {
		out = append(out, a.info)
	}
	return out
}

// Active returns the number of running subagents.
func (r *Runtime) Active() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active
}

func wfErr(code wfcore.WFCode, op, msg string) error {
	return &wfcore.WFError{Code: code, Op: op, Msg: msg}
}
