package wfshell

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const runSchema = `{
  "type":"object",
  "properties":{"command":{"type":"string"},"cwd":{"type":"string"},"env":{"type":"object"},"timeout_s":{"type":"integer","minimum":0},"block_until_ms":{"type":"integer","minimum":0},"background":{"type":"boolean"}},
  "required":["command"],"additionalProperties":false
}`

const waitSchema = `{
  "type":"object",
  "properties":{"id":{"type":"string"},"timeout_ms":{"type":"integer","minimum":0}},
  "required":["id"],"additionalProperties":false
}`

const stopSchema = `{
  "type":"object",
  "properties":{"id":{"type":"string"}},
  "required":["id"],"additionalProperties":false
}`

// RunShellTool is the model-facing `run_shell` tool.
type RunShellTool struct{ S *Service }

func (t RunShellTool) Schema() json.RawMessage { return json.RawMessage(runSchema) }
func (RunShellTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (RunShellTool) RequiresCapability() wfcore.CapabilityMask {
	return wfcore.CapProcSpawn | wfcore.CapFSWrite
}
func (RunShellTool) IsReadOnly() bool              { return false }
func (RunShellTool) RequiresUserInteraction() bool { return false }
func (t RunShellTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Command      string            `json:"command"`
		Cwd          *string           `json:"cwd"`
		Env          map[string]string `json:"env"`
		TimeoutS     *uint64           `json:"timeout_s"`
		BlockUntilMs *uint64           `json:"block_until_ms"`
		Background   bool              `json:"background"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return result(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.Run(ctx, ShellReq{Command: req.Command, Cwd: req.Cwd, Env: req.Env, TimeoutS: req.TimeoutS, BlockUntilMs: req.BlockUntilMs, Background: req.Background,
		Progress: chunkProgress(ctx)})
	if err != nil {
		return result(wfcore.CodeOf(err), err.Error()), nil
	}
	switch v := out.(type) {
	case *Completed:
		r := &wfcore.ToolResult{Content: v.Output.Text}
		if v.ExitCode != 0 {
			r.IsError = true
			r.Content = fmt.Sprintf("WF3301: exit %d\n%s", v.ExitCode, v.Output.Text)
		}
		return r, nil
	case *Backgrounded:
		return &wfcore.ToolResult{Content: fmt.Sprintf("backgrounded job %s\n%s", v.JobID, v.Output.Text)}, nil
	case *TimedOut:
		return result(wfcore.WF3302, fmt.Sprintf("timed out after %ds\n%s", v.TimeoutS, v.Output.Text)), nil
	default:
		return result(wfcore.WF3301, "unknown shell result"), nil
	}
}

// chunkProgress turns shell output into throttled progress frames so a long
// build streams to the frontend while it runs, without flooding the sink (a
// chatty command writes thousands of small chunks per second).
func chunkProgress(ctx context.Context) func(string) {
	var mu sync.Mutex
	var last time.Time
	var pending strings.Builder
	return func(chunk string) {
		mu.Lock()
		if pending.Len() < 64<<10 {
			pending.WriteString(chunk)
		}
		now := time.Now()
		if now.Sub(last) < 250*time.Millisecond {
			mu.Unlock()
			return
		}
		text := pending.String()
		pending.Reset()
		last = now
		mu.Unlock()
		if text == "" {
			return
		}
		if len(text) > 2048 {
			text = text[len(text)-2048:]
		}
		wfcore.ReportToolProgress(ctx, "output_chunk", map[string]any{"text": text})
	}
}

// WaitJobTool is the model-facing `wait_job` tool.
type WaitJobTool struct{ S *Service }

func (t WaitJobTool) Schema() json.RawMessage { return json.RawMessage(waitSchema) }
func (WaitJobTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (WaitJobTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapProcSpawn }
func (WaitJobTool) IsReadOnly() bool                          { return false }
func (WaitJobTool) RequiresUserInteraction() bool             { return false }
func (t WaitJobTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		ID        string `json:"id"`
		TimeoutMs int64  `json:"timeout_ms"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return result(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.WaitJob(ctx, JobID(req.ID), time.Duration(req.TimeoutMs)*time.Millisecond)
	if err != nil {
		return result(wfcore.CodeOf(err), err.Error()), nil
	}
	r := &wfcore.ToolResult{Content: out.Output.Text}
	if out.ExitCode != 0 {
		r.IsError = true
		r.Content = fmt.Sprintf("WF3301: exit %d\n%s", out.ExitCode, out.Output.Text)
	}
	return r, nil
}

// StopJobTool is the model-facing `stop_job` tool.
type StopJobTool struct{ S *Service }

func (t StopJobTool) Schema() json.RawMessage { return json.RawMessage(stopSchema) }
func (StopJobTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (StopJobTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapProcSpawn }
func (StopJobTool) IsReadOnly() bool                          { return false }
func (StopJobTool) RequiresUserInteraction() bool             { return false }
func (t StopJobTool) Invoke(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return result(wfcore.WF3001, err.Error()), nil
	}
	info, err := t.S.StopJob(JobID(req.ID))
	if err != nil {
		return result(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: fmt.Sprintf("job %s %s", info.ID, info.State)}, nil
}

func result(code wfcore.WFCode, msg string) *wfcore.ToolResult {
	if code == "" {
		code = wfcore.WF3301
	}
	return &wfcore.ToolResult{Content: string(code) + ": " + msg, IsError: true}
}

func (RunShellTool) Description() string {
	return "Run a shell command and return its stdout/stderr. Input: command, optional cwd, timeout_s."
}

func (WaitJobTool) Description() string { return "Wait for a background shell job to finish." }

func (StopJobTool) Description() string { return "Stop a running background shell job." }
