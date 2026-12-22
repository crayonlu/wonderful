package wfrun_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfpolicy"
	"github.com/crayonlu/wonderful/internal/wfrun"
)

type guardTool struct{ readOnly bool }

func (g guardTool) Schema() json.RawMessage                              { return json.RawMessage(`{"type":"object"}`) }
func (g guardTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelSafe }
func (g guardTool) RequiresCapability() wfcore.CapabilityMask            { return 0 }
func (g guardTool) IsReadOnly() bool                                     { return g.readOnly }
func (g guardTool) RequiresUserInteraction() bool                        { return false }
func (g guardTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{}, nil
}

// AC-02: the trust guard blocks writers and lets read-only tools through.
func TestPolicyWriteGuardBlocksWriters(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".wf"), 0o700); err != nil {
		t.Fatal(err)
	}
	projectFile := filepath.Join(ws, ".wf", "config.toml")
	if err := os.WriteFile(projectFile, []byte("[policy]\nnote = \"p\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: wfconfig.Options{
		Home: dir, Cwd: ws, Env: map[string]string{},
		UserFile:     filepath.Join(dir, "user.toml"),
		ProjectFile:  projectFile,
		ManagedFiles: []string{filepath.Join(dir, "requirements.toml")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	guard := wfrun.PolicyWriteGuard(pol)
	if guard == nil {
		t.Fatal("untrusted project produced no guard")
	}
	ctx := context.Background()
	if err := guard(ctx, wfcore.ToolCall{Name: "read_file"}, guardTool{readOnly: true}); err != nil {
		t.Fatalf("read-only tool blocked: %v", err)
	}
	err = guard(ctx, wfcore.ToolCall{Name: "write_file"}, guardTool{readOnly: false})
	if wfcore.CodeOf(err) != wfcore.WF6503 {
		t.Fatalf("writer error = %v, want WF6503", err)
	}

	trusted, err := wfpolicy.Load(wfpolicy.Options{Config: wfconfig.Options{
		Home: dir, Cwd: ws, Env: map[string]string{}, TrustProject: true,
		UserFile:     filepath.Join(dir, "user.toml"),
		ProjectFile:  projectFile,
		ManagedFiles: []string{filepath.Join(dir, "requirements.toml")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if wfrun.PolicyWriteGuard(trusted) != nil {
		t.Fatal("trusted project must not install a guard")
	}
}
