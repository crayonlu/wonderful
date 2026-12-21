//go:build unix

package wftestkit

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"time"

	"github.com/creack/pty"
)

func runPTY(ctx context.Context, path string, args []string, sb *Sandbox, extra map[string]string) (*RunResult, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = childEnv(sb, extra)
	ptmx, err := pty.Start(cmd)
	if err != nil {
		return nil, err
	}
	defer ptmx.Close()
	start := time.Now()
	var buf bytes.Buffer
	_, readErr := io.Copy(&buf, ptmx)
	waitErr := cmd.Wait()
	res := &RunResult{Stdout: buf.String(), Duration: time.Since(start), Env: cmd.Env}
	if ee, ok := waitErr.(*exec.ExitError); ok {
		res.ExitCode = ee.ExitCode()
		return res, nil
	}
	if waitErr != nil {
		return res, waitErr
	}
	if readErr != nil && readErr != io.EOF {
		return res, readErr
	}
	return res, nil
}
