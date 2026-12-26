package wfsubagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"syscall"
	"time"
)

// External tool identifiers accepted by SpawnReq.External.
const (
	ExternalClaude = "claude"
	ExternalCodex  = "codex"
	ExternalGrok   = "grok"
)

// ExternalRunner runs a third-party coding agent CLI non-interactively as a
// subagent. It never touches the parent session's history: the prompt is passed
// on the command line and the child's stdout is returned as the result.
type ExternalRunner struct {
	// Dir is the working directory for spawned children (empty = inherit).
	Dir string
	// Lookup resolves a tool name to a binary path. Default is exec.LookPath.
	Lookup func(name string) (string, error)
}

// BuildCommand returns the command and arguments for one external tool.
func (r *ExternalRunner) BuildCommand(tool, prompt string) (string, []string, error) {
	name := tool
	switch tool {
	case ExternalClaude:
		name = "claude"
	case ExternalCodex:
		name = "codex"
	case ExternalGrok:
		name = "grok"
	default:
		return "", nil, fmt.Errorf("unknown external subagent %q", tool)
	}
	lookup := r.Lookup
	if lookup == nil {
		lookup = exec.LookPath
	}
	path, err := lookup(name)
	if err != nil {
		return "", nil, &wfcore.WFError{Code: wfcore.WF5107, Op: "external_missing",
			Msg:  "external subagent binary not installed: " + tool,
			Hint: "install " + name + " or choose another External backend"}
	}
	switch tool {
	case ExternalClaude:
		// claude -p <prompt> --output-format text prints only the final text.
		return path, []string{"-p", prompt, "--output-format", "text"}, nil
	case ExternalCodex:
		// codex exec <prompt> runs non-interactively.
		return path, []string{"exec", "--skip-git-repo-check", prompt}, nil
	case ExternalGrok:
		// grok -p <prompt> --output-format plain runs one turn.
		return path, []string{"-p", prompt, "--output-format", "plain"}, nil
	}
	return "", nil, fmt.Errorf("unknown external subagent %q", tool)
}

// Run implements Runner.
func (r *ExternalRunner) Run(ctx context.Context, req SpawnReq) (Result, error) {
	tool := req.External
	if tool == "" {
		return Result{}, errors.New("external runner needs SpawnReq.External")
	}
	path, args, err := r.BuildCommand(tool, req.Prompt)
	if err != nil {
		return Result{}, err
	}
	cmd := exec.Command(path, args...)
	switch {
	case req.Cwd != "":
		// Per-spawn worktree takes priority so a worktree-isolated subagent's
		// writes land there even when the runner has a static Dir configured.
		cmd.Dir = req.Cwd
	case r.Dir != "":
		cmd.Dir = r.Dir
	}
	// Own process group so a timeout kills the agent and any tool children it
	// spawned, not just the top-level binary.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return Result{Output: strings.TrimSpace(stdout.String()), StopReason: StopAborted}, ctx.Err()
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return Result{Output: strings.TrimSpace(stdout.String())}, fmt.Errorf("%s exited: %s", tool, msg)
	}
	return Result{Output: strings.TrimSpace(stdout.String()), StopReason: StopCompleted}, nil
}

// MultiRunner routes External requests to ExternalRunner and everything else to
// Inner.
type MultiRunner struct {
	Inner    Runner
	External *ExternalRunner
}

func (m *MultiRunner) Run(ctx context.Context, req SpawnReq) (Result, error) {
	if req.External != "" {
		ext := m.External
		if ext == nil {
			ext = &ExternalRunner{}
		}
		return ext.Run(ctx, req)
	}
	if m.Inner == nil {
		return Result{}, errors.New("no in-process runner configured")
	}
	return m.Inner.Run(ctx, req)
}
