package wfrun_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/internal/wfwirecheck"
)

func reviewRunConfig(t *testing.T, baseURL, extra string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "wf.toml")
	body := `[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = ` + jsonString(baseURL) + `
model = "fake/model"
api_key_env = "WF_FAKE_KEY"
` + extra
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Real wf run --output-format stream-json through the binary: NDJSON must be
// dense-seq valid JSON, run_result last and non-empty, tool secrets redacted
// both on the wire to provider and in every session DB/WAL file.
func TestBinaryStreamJSONIsDenseAndRedactedEverywhere(t *testing.T) {
	secret := "sk-ant-api03-ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcdef"
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("r1", "read", `{"path":"secret.txt"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("finished safely", "stop", nil)))
	sb := wftestkit.NewSandbox(t)
	ws := filepath.Join(sb.State, "ws")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	sb.Work = ws
	if err := os.WriteFile(filepath.Join(ws, "secret.txt"), []byte("key = "+secret), 0o600); err != nil {
		t.Fatal(err)
	}
	sessDir := filepath.Join(sb.State, "sessions")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{
		"run", "--prompt", "read secret.txt", "--output-format", "stream-json",
		"--session-id", "bin-sec", "--retries", "0",
	}, sb, map[string]string{
		"WF_CONFIG":           reviewRunConfig(t, p.BaseURL(), ""),
		"WF_SESSION_DIR":      sessDir,
		"WF_FAKE_KEY":         "test-key",
		"WF_WORKSPACE":        ws,
		"WF_CREDENTIALS_PATH": filepath.Join(sb.Tmp, "creds.toml"),
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exit=%d err=%v stderr=%s", res.ExitCode, err, res.Stderr)
	}

	objs, issues := wfwirecheck.NDJSONIssues([]byte(res.Stdout), true)
	if len(issues) != 0 {
		t.Fatalf("stream-json NDJSON invalid: %v", issues)
	}
	if len(objs) == 0 || objs[len(objs)-1]["type"] != "run_result" {
		t.Fatal("last stream-json record is not run_result")
	}
	if txt, _ := objs[len(objs)-1]["text"].(string); txt == "" {
		t.Fatal("run_result has empty text")
	}

	// Check wire bodies and durable SQLite files for raw secret.
	var secrets = []string{secret}
	for i, b := range p.Bodies() {
		if hits := wfwirecheck.SecretHits("provider-req", []byte(b), secrets); len(hits) != 0 {
			t.Fatalf("provider HTTP request %d leaked secret", i)
		}
	}
	_ = filepath.Walk(sessDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr == nil && strings.Contains(string(b), secret) {
			t.Fatalf("session file %s contains raw secret", path)
		}
		return nil
	})

	if root := os.Getenv("WF_CAPTURE_DIR"); root != "" {
		sub := filepath.Join(root, "headless-redaction")
		_ = os.MkdirAll(sub, 0o700)
		_ = os.WriteFile(filepath.Join(sub, "stdout.ndjson"), []byte(res.Stdout), 0o600)
		_ = os.WriteFile(filepath.Join(sub, "stderr.txt"), []byte(res.Stderr), 0o600)
		for i, b := range p.Bodies() {
			_ = os.WriteFile(filepath.Join(sub, string(rune('0'+i))+".req.json"), []byte(b), 0o600)
		}
	}
}

// Telemetry store directory blocked by a regular file: telemetry must fail
// open and the real binary turn still completes cleanly.
func TestBinaryTelemetryOpenFailureIsFailOpen(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("ok turn", "stop", nil)))
	sb := wftestkit.NewSandbox(t)
	blocker := filepath.Join(sb.Tmp, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgExtra := "\nenable = [\"core.telemetry\"]\n" +
		"[plugins.options.\"core.telemetry\"]\nenabled = true\ndir = " + jsonString(blocker+"/sub") + "\n"
	// Note: enable must live under [plugins], before provider section.
	cfgPath := reviewRunConfig(t, p.BaseURL(), "")
	cfgBody := strings.Replace(readFileString(t, cfgPath), "[plugins]\npreset = \"headless\"\n",
		"[plugins]\npreset = \"headless\"\nenable = [\"core.telemetry\"]\n", 1) +
		"\n[plugins.options.\"core.telemetry\"]\nenabled = true\ndir = " + jsonString(blocker+"/sub") + "\n"
	_ = cfgExtra
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{
		"run", "--prompt", "say ok", "--output-format", "json", "--session-id", "tel-1", "--retries", "0",
	}, sb, map[string]string{
		"WF_CONFIG":           cfgPath,
		"WF_SESSION_DIR":      filepath.Join(sb.State, "sessions"),
		"WF_FAKE_KEY":         "test-key",
		"WF_WORKSPACE":        sb.Home,
		"WF_CREDENTIALS_PATH": filepath.Join(sb.Tmp, "creds.toml"),
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("telemetry failure broke run: exit=%d err=%v stderr=%s", res.ExitCode, err, res.Stderr)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil || out["text"] != "ok turn" {
		t.Fatalf("unexpected output: %v %s", err, res.Stdout)
	}
}

// Managed lock conflict: user config writes a locked key value that differs
// from managed values -> WF6501 and zero model requests.
func TestBinaryManagedLockConflictNeverCallsProvider(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("should not run", "stop", nil)))
	sb := wftestkit.NewSandbox(t)
	managedPath := filepath.Join(sb.Tmp, "managed.toml")
	managed := `[requirements]
lock = ["plugins.options.provider.goai.default_model"]
[requirements.values]
"plugins.options.provider.goai.default_model" = "managed/model"
`
	if err := os.WriteFile(managedPath, []byte(managed), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := reviewRunConfig(t, p.BaseURL(), "")
	body := strings.Replace(readFileString(t, cfgPath), `default_model = "fake/model"`, `default_model = "user-conflict/model"`, 1)
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "lock-1", "--retries", "0",
	}, sb, map[string]string{
		"WF_CONFIG":      cfgPath,
		"WF_MANAGED":     managedPath,
		"WF_SESSION_DIR": filepath.Join(sb.State, "sessions"),
		"WF_FAKE_KEY":    "test-key",
		"WF_WORKSPACE":   sb.Home,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "WF6501") {
		t.Fatalf("expected WF6501 lock conflict failure: exit=%d stderr=%s", res.ExitCode, res.Stderr)
	}
	if p.Hits() != 0 {
		t.Fatalf("provider called %d times despite lock conflict", p.Hits())
	}
}
