//go:build !unix

package wftestkit

import (
	"context"
	"fmt"
)

func runPTY(context.Context, string, []string, *Sandbox, map[string]string) (*RunResult, error) {
	return nil, fmt.Errorf("wftestkit: pty harness is unix-only")
}

func runPTYInput(context.Context, string, []string, string, *Sandbox, map[string]string) (*RunResult, error) {
	return nil, fmt.Errorf("wftestkit: pty harness is unix-only")
}
