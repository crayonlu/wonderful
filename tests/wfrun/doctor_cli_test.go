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
)

// wf doctor reports the telemetry ledger the engine actually wrote.
func TestDoctorCLIReportsTelemetrySpans(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)))
	sb := wftestkit.NewSandbox(t)
	telDir := filepath.Join(sb.State, "telemetry")
	cfgPath := reviewRunConfig(t, p.BaseURL(), "")
	body := strings.Replace(readFileString(t, cfgPath), "[plugins]\npreset = \"headless\"\n",
		"[plugins]\npreset = \"headless\"\nenable = [\"core.telemetry\"]\n", 1) +
		"\n[plugins.options.\"core.telemetry\"]\nenabled = true\ndir = " + jsonString(telDir) + "\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"WF_CONFIG":           cfgPath,
		"WF_SESSION_DIR":      filepath.Join(sb.State, "sessions"),
		"WF_FAKE_KEY":         "test-key",
		"WF_WORKSPACE":        sb.Home,
		"WF_CREDENTIALS_PATH": filepath.Join(sb.Tmp, "creds.toml"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "doc-1", "--retries", "0",
	}, sb, env)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("run exit=%d err=%v stderr=%s", res.ExitCode, err, res.Stderr)
	}

	doc, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{"doctor", "--json"}, sb, env)
	if err != nil || doc.ExitCode != 0 {
		t.Fatalf("doctor exit=%d err=%v stderr=%s", doc.ExitCode, err, doc.Stderr)
	}
	var sum struct {
		Spans  int64 `json:"spans"`
		Events int64 `json:"events"`
	}
	if err := json.Unmarshal([]byte(doc.Stdout), &sum); err != nil {
		t.Fatalf("doctor --json is not JSON: %v\n%s", err, doc.Stdout)
	}
	if sum.Spans < 1 {
		t.Fatalf("doctor saw no telemetry spans after a real run: %+v", sum)
	}
}
