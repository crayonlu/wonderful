package wfhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// RunCommand executes one hook as `sh -c <command>` with the JSON payload on
// stdin. Exit 0 means allow, exit 2 means deny/block, anything else is a failure
// the dispatcher treats as fail-open.
func RunCommand(ctx context.Context, h Hook, payload []byte) (Result, error) {
	runCtx, cancel := context.WithTimeout(ctx, Timeout(h))
	defer cancel()

	cmd := exec.CommandContext(runCtx, "sh", "-c", h.Command)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Env = append(os.Environ(),
		"CLAUDE_HOOK_EVENT="+string(h.Event),
		"WF_HOOK_EVENT="+string(h.Event),
	)
	// The hook runs in its own process group so a timed-out command takes its
	// children (e.g. `sh -c "sleep 5"`) with it instead of leaving them holding
	// the stdout pipe open.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 200 * time.Millisecond
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)

	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return Result{}, &wfcore.WFError{Code: wfcore.WF6401, Op: "hook_timeout",
			Msg: fmt.Sprintf("hook %s timed out after %dms", h.Event, h.timeoutMS())}
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			if ee.ExitCode() == 2 {
				reason := strings.TrimSpace(errb.String())
				if reason == "" {
					reason = strings.TrimSpace(out.String())
				}
				return Result{Decision: Deny, Reason: reason}, nil
			}
			return Result{}, fmt.Errorf("hook exited %d", ee.ExitCode())
		}
		return Result{}, err
	}
	return parseStdout(out.String())
}

func parseStdout(s string) (Result, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return Result{Decision: Allow}, nil
	}
	if !strings.HasPrefix(trimmed, "{") {
		// Plain text on stdout is context for the model, not a failure.
		return Result{Decision: Allow, AdditionalContext: []string{trimmed}}, nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return Result{}, fmt.Errorf("hook printed invalid JSON")
	}
	dec, reason, updated, ctxParts := normalizeDecision(raw)
	return Result{Decision: dec, Reason: reason, UpdatedInput: updated, AdditionalContext: ctxParts}, nil
}
