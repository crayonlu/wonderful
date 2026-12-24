// Package wfshell implements the shell tool (issue 0303): process-group jobs,
// foreground→background promotion, bounded output and a never-evict-running job table.
package wfshell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config controls the shell service.
type Config struct {
	MaxOutputBytes   int
	HeadBytes        int
	ForegroundBudget time.Duration
	Grace            time.Duration
	WaitDelay        time.Duration
	MaxJobs          int
	BackgroundCap    time.Duration
	SpillDir         string
}

func (c Config) withDefaults() Config {
	if c.MaxOutputBytes <= 0 {
		c.MaxOutputBytes = 24576
	}
	if c.HeadBytes <= 0 || c.HeadBytes >= c.MaxOutputBytes {
		c.HeadBytes = 6144
	}
	if c.ForegroundBudget <= 0 {
		c.ForegroundBudget = 60 * time.Second
	}
	if c.Grace <= 0 {
		c.Grace = time.Second
	}
	if c.WaitDelay <= 0 {
		c.WaitDelay = 2 * time.Second
	}
	if c.MaxJobs <= 0 {
		c.MaxJobs = 64
	}
	if c.SpillDir == "" {
		c.SpillDir = filepath.Join(os.TempDir(), "wf-shell-spill")
	}
	return c
}

// ShellReq is a shell request.
type ShellReq struct {
	Command      string
	Cwd          *string
	Env          map[string]string
	TimeoutS     *uint64
	BlockUntilMs *uint64
	Background   bool
	// Progress, when set, receives output chunks while the command runs.
	Progress func(string)
}

// ShellOut is sealed: Completed | Backgrounded | TimedOut.
type ShellOut interface{ isShellOut() }

type Completed struct {
	ExitCode int32
	Output   ShapedOutput
	WallMs   uint64
}
type Backgrounded struct {
	JobID  JobID
	Output ShapedOutput
}
type TimedOut struct {
	TimeoutS uint64
	Output   ShapedOutput
}

func (Completed) isShellOut()    {}
func (Backgrounded) isShellOut() {}
func (TimedOut) isShellOut()     {}

// Service is the in-process shell implementation.
type Service struct {
	root        string
	cfg         Config
	mu          sync.Mutex
	jobs        map[JobID]*Job
	seq         int
	sandbox     wfcore.Sandbox
	sandboxCaps wfcore.CapabilityMask
}

// SetSandbox installs an OS confinement backend for run_shell (0502).
func (s *Service) SetSandbox(sb wfcore.Sandbox) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sandbox = sb
}

// SetSandboxCapabilities sets the capability mask the shell asks the sandbox
// for. The default is filesystem writes without network.
func (s *Service) SetSandboxCapabilities(caps wfcore.CapabilityMask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sandboxCaps = caps
}

// New creates a service rooted at root.
func New(root string, cfg Config) (*Service, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return &Service{root: filepath.Clean(abs), cfg: cfg.withDefaults(), jobs: map[JobID]*Job{}}, nil
}

// Root is the canonical workspace root.
func (s *Service) Root() string { return s.root }

type process struct {
	cmd      *exec.Cmd
	pgid     int
	col      *collector
	done     chan struct{}
	mu       sync.Mutex
	killed   bool
	exitCode int
	waitErr  error
}

func (p *process) wait() {
	defer p.col.close()
	err := p.cmd.Wait()
	p.waitErr = err
	if ee, ok := err.(*exec.ExitError); ok {
		p.exitCode = ee.ExitCode()
	} else if err == nil {
		p.exitCode = 0
	} else {
		p.exitCode = -1
	}
	close(p.done)
}

func (p *process) kill(grace time.Duration) {
	p.mu.Lock()
	if p.killed {
		p.mu.Unlock()
		return
	}
	p.killed = true
	p.mu.Unlock()
	if p.pgid > 0 {
		_ = syscall.Kill(-p.pgid, syscall.SIGTERM)
	}
	select {
	case <-p.done:
		return
	case <-time.After(grace):
	}
	if p.pgid > 0 {
		_ = syscall.Kill(-p.pgid, syscall.SIGKILL)
	}
	<-p.done
}

// Run executes a command with the 0303 foreground/background semantics.
func (s *Service) Run(ctx context.Context, req ShellReq) (ShellOut, error) {
	if strings.HasSuffix(strings.TrimSpace(req.Command), "&") {
		return nil, &wfcore.WFError{Code: wfcore.WF3304, Op: "background_operator",
			Msg: "trailing & is not supported", Hint: "use background=true instead"}
	}
	if req.TimeoutS != nil && *req.TimeoutS == 0 && !req.Background {
		return nil, &wfcore.WFError{Code: wfcore.WF3302, Op: "invalid_timeout",
			Msg: "timeout_s=0 is only allowed with background=true"}
	}
	cwd, err := s.resolveCwd(req.Cwd)
	if err != nil {
		return nil, err
	}
	col := newCollector(s.cfg)
	col.setProgress(req.Progress)
	cmd := exec.Command("/bin/sh", "-c", req.Command)
	cmd.Dir = cwd
	cmd.Env = s.envFor(req.Env)
	cmd.Stdout = col
	cmd.Stderr = col
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = s.cfg.WaitDelay
	s.mu.Lock()
	sb, caps := s.sandbox, s.sandboxCaps
	s.mu.Unlock()
	if sb != nil {
		if caps == 0 {
			caps = wfcore.CapFSWrite
		}
		pol, err := sb.PolicyFor(caps)
		if err != nil {
			return nil, err
		}
		// Confinement errors refuse the command; we never retry unsandboxed.
		if err := sb.Confine(cmd, pol); err != nil {
			return nil, err
		}
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, pgid: cmd.Process.Pid, col: col, done: make(chan struct{})}
	go p.wait()

	budget := s.cfg.ForegroundBudget
	if req.BlockUntilMs != nil {
		budget = time.Duration(*req.BlockUntilMs) * time.Millisecond
	}
	if req.Background || budget == 0 {
		id := s.addJob(p)
		out, err := col.Shape()
		if err != nil {
			return nil, err
		}
		return &Backgrounded{JobID: id, Output: out}, nil
	}
	fg := time.NewTimer(budget)
	defer fg.Stop()
	var timeout <-chan time.Time
	var timeoutS uint64
	if req.TimeoutS != nil && *req.TimeoutS > 0 {
		timeoutS = *req.TimeoutS
		t := time.NewTimer(time.Duration(timeoutS) * time.Second)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case <-p.done:
		out, err := col.Shape()
		if err != nil {
			return nil, err
		}
		return &Completed{ExitCode: int32(p.exitCode), Output: out, WallMs: uint64(time.Since(start).Milliseconds())}, nil
	case <-fg.C:
		id := s.addJob(p)
		out, err := col.Shape()
		if err != nil {
			return nil, err
		}
		return &Backgrounded{JobID: id, Output: out}, nil
	case <-timeout:
		p.kill(s.cfg.Grace)
		out, err := col.Shape()
		if err != nil {
			return nil, err
		}
		return &TimedOut{TimeoutS: timeoutS, Output: out}, nil
	case <-ctx.Done():
		p.kill(s.cfg.Grace)
		return nil, &wfcore.WFError{Code: wfcore.WF3302, Op: "interrupted", Msg: "shell interrupted"}
	}
}

func (s *Service) resolveCwd(cwd *string) (string, error) {
	if cwd == nil || *cwd == "" {
		return s.root, nil
	}
	abs := *cwd
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.root, abs)
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	rel, err := filepath.Rel(s.root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", &wfcore.WFError{Code: wfcore.WF3305, Op: "cwd_outside_workspace",
			Msg: "cwd is outside workspace: " + *cwd}
	}
	return abs, nil
}

func (s *Service) envFor(extra map[string]string) []string {
	out := make([]string, 0)
	for _, kv := range os.Environ() {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		up := strings.ToUpper(name)
		if strings.Contains(up, "KEY") || strings.Contains(up, "SECRET") || strings.Contains(up, "TOKEN") || strings.Contains(up, "PASSWORD") {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}
