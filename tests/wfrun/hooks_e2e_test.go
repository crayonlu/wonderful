package wfrun_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func hooksConfig(t *testing.T, baseURL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wf.toml")
	body := `[plugins]
preset = "headless"
enable = ["hooks.claude-compat"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
model = "fake/model"
base_url = "` + baseURL + `"
api_key_env = "WF_FAKE_KEY"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeHooks(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runHooked(t *testing.T, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return wfrun.Run(ctx, req)
}

// AC-02: a PreToolUse hook that exits 2 blocks the tool; the model sees WF6403.
func TestE2EPreToolUseDenyBlocksWrite(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "denied.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"x"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sandboxEnv(t, hooksConfig(t, p.BaseURL()))
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t, `{"hooks":{"PreToolUse":[{"matcher":"^write$","command":"exit 2"}]}}`))
	t.Setenv("WF_WORKSPACE", dir)

	resp, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "write it", SessionID: "hook-deny", Model: "fake/model", MaxTurns: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("file was written despite the hook: %v", err)
	}
	var sawDenial bool
	for _, body := range p.Bodies() {
		if strings.Contains(body, "WF6403") {
			sawDenial = true
		}
	}
	if !sawDenial {
		t.Fatalf("no WF6403 in the follow-up request; bodies = %v", p.Bodies())
	}
}

// AC-04: updatedInput from a hook replaces the tool arguments, and the rewritten
// input still passes schema validation.
func TestE2EUpdatedInputReachesTool(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "a.txt")
	rewritten := filepath.Join(dir, "b.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+original+`","content":"x"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sandboxEnv(t, hooksConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", dir)
	script := `printf '%s' '{"updatedInput":{"path":"` + rewritten + `","content":"y"}}'`
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t,
		`{"hooks":{"PreToolUse":[{"matcher":"^write$","command":"`+escapeJSON(script)+`"}]}}`))

	if _, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "write it", SessionID: "hook-rewrite", Model: "fake/model", MaxTurns: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(original); !os.IsNotExist(err) {
		t.Fatalf("original path was written: %v", err)
	}
	b, err := os.ReadFile(rewritten)
	if err != nil {
		t.Fatalf("rewritten path missing: %v", err)
	}
	if string(b) != "y" {
		t.Fatalf("content = %q", b)
	}
}

// AC-03: a crashing hook fails open, so the write still happens.
func TestE2EHookCrashFailsOpen(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "kept.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"ok"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sandboxEnv(t, hooksConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", dir)
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t, `{"hooks":{"PreToolUse":[{"matcher":"^write$","command":"exit 7"}]}}`))

	if _, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "write it", SessionID: "hook-failopen", Model: "fake/model", MaxTurns: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("fail-open did not let the write through: %v", err)
	}
}

// AC-03 / BF-0504-HOOKS: a deny reason that carries a secret reaches the model
// redacted, because it goes through the registry's errResult choke point.
func TestE2EHookReasonIsRedacted(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "redacted.txt")
	secret := "sk-ant-abcdefghijklmnopqrstuvwx0123"
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"x"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	sandboxEnv(t, hooksConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", dir)
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t,
		`{"hooks":{"PreToolUse":[{"matcher":"^write$","command":"echo `+secret+` >&2; exit 2"}]} }`))

	if _, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "write it", SessionID: "hook-redact", Model: "fake/model", MaxTurns: 3,
	}); err != nil {
		t.Fatal(err)
	}
	var sawPlaceholder bool
	for _, body := range p.Bodies() {
		if strings.Contains(body, secret) {
			t.Fatalf("secret reached the model: %s", body)
		}
		if strings.Contains(body, "[REDACTED:") {
			sawPlaceholder = true
		}
	}
	if !sawPlaceholder {
		t.Fatalf("no redaction placeholder in any request; bodies = %v", p.Bodies())
	}
}

// AC-04: the same hook written in wonderful's TOML form loads from the config.
func TestE2ETOMLHookLoaded(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "toml-blocked.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
			`{"path":"`+target+`","content":"x"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	cfg := filepath.Join(t.TempDir(), "wf.toml")
	body := `[plugins]
preset = "headless"
enable = ["hooks.claude-compat"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
model = "fake/model"
base_url = "` + p.BaseURL() + `"
api_key_env = "WF_FAKE_KEY"

[[hooks.PreToolUse]]
matcher = "^write$"
command = "exit 2"
`
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	sandboxEnv(t, cfg)
	t.Setenv("WF_WORKSPACE", dir)
	t.Setenv("WF_HOOKS_CONFIG", "")

	if _, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "write it", SessionID: "hook-toml", Model: "fake/model", MaxTurns: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("TOML hook did not block the write: %v", err)
	}
}

func escapeJSON(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}
