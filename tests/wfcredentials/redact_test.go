package wfcredentials_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcredentials"
	"github.com/crayonlu/wonderful/internal/wfoutput"
	"github.com/crayonlu/wonderful/internal/wfredact"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/internal/wftool"
)

func seedCredential(t *testing.T, path, ref, secret string) {
	t.Helper()
	s, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Insert(context.Background(), wfcore.CredentialRef(ref), secret); err != nil {
		t.Fatal(err)
	}
}

func startGraph(t *testing.T, credPath string) *wfcore.Running {
	t.Helper()
	t.Setenv("WF_CREDENTIALS_PATH", credPath)
	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Enable: []wfcore.PluginID{
		wfcredentials.PluginID, wfredact.PluginID, wftool.PluginID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := g.Instantiate()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(run.Shutdown)
	return run
}

type echoTool struct{ payload string }

func (e echoTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}
func (e echoTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (e echoTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (e echoTool) IsReadOnly() bool                          { return true }
func (e echoTool) RequiresUserInteraction() bool             { return false }
func (e echoTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Name: "echo", Content: e.payload}, nil
}

// AC-02: a resolved credential is redacted before shaping, so the spilled copy
// and the model-facing text never hold the value.
func TestCredentialSecretRedactedBeforeSpill(t *testing.T) {
	dir := t.TempDir()
	secret := "sk-spill-must-not-hold-this-7d31"
	credPath := filepath.Join(dir, "credentials.toml")
	seedCredential(t, credPath, "qiniu/main", secret)
	run := startGraph(t, credPath)
	store, ok := wfcore.Get[wfcore.CredentialStore](run.Ctx(wfcredentials.PluginID))
	if !ok {
		t.Fatal("no CredentialStore")
	}
	ctx := context.Background()
	if _, err := store.Resolve(ctx, "qiniu/main"); err != nil {
		t.Fatal(err)
	}
	red, ok := wfcore.Get[wfcore.SecretRedactor](run.Ctx(wfredact.PluginID))
	if !ok {
		t.Fatal("no SecretRedactor")
	}
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](run.Ctx(wftool.PluginID))
	if !ok {
		t.Fatal("no ToolRegistrar")
	}
	registry, ok := reg.(*wftool.Registry)
	if !ok {
		t.Fatalf("registrar type = %T", reg)
	}
	registry.SetRedactor(red.Redact)
	shaperCfg, err := wfoutput.LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	shaperCfg.SpillDir = filepath.Join(dir, "spill")
	registry.SetShaper(wfoutput.NewService(shaperCfg).ShapeResult)

	var pad strings.Builder
	for i := 0; i < 1500; i++ {
		fmt.Fprintf(&pad, "padding line %d for the shaper\n", i)
	}
	payload := "leaked: " + secret + "\n" + pad.String()
	if err := reg.Register("echo", echoTool{payload: payload}); err != nil {
		t.Fatal(err)
	}
	results, err := registry.ExecuteBatch(ctx, []wfcore.ToolCall{{ID: "c1", Name: "echo", Args: json.RawMessage(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	if strings.Contains(results[0].Content, secret) {
		t.Fatalf("model text leaked the secret: %s", results[0].Content)
	}
	if !strings.Contains(results[0].Content, "[REDACTED:credential:0]") {
		t.Fatalf("model text lacks the credential placeholder: %s", results[0].Content)
	}
	var files int
	err = filepath.Walk(shaperCfg.SpillDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("spill file %s leaked the secret", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("nothing was spilled; the test proves nothing")
	}
}

// AC-02: the persisted vault holds origin labels, never values.
func TestVaultHoldsOriginNotSecret(t *testing.T) {
	dir := t.TempDir()
	secret := "sk-vault-must-not-hold-this-2c88"
	credPath := filepath.Join(dir, "credentials.toml")
	seedCredential(t, credPath, "qiniu/main", secret)
	run := startGraph(t, credPath)
	store, ok := wfcore.Get[wfcore.CredentialStore](run.Ctx(wfcredentials.PluginID))
	if !ok {
		t.Fatal("no CredentialStore")
	}
	ctx := context.Background()
	if _, err := store.Resolve(ctx, "qiniu/main"); err != nil {
		t.Fatal(err)
	}
	red, ok := wfcore.Get[wfcore.SecretRedactor](run.Ctx(wfredact.PluginID))
	if !ok {
		t.Fatal("no SecretRedactor")
	}
	if out := red.Redact("value=" + secret); strings.Contains(out, secret) {
		t.Fatalf("redact leaked: %s", out)
	}
	vaultPath := filepath.Join(dir, "vault.json")
	saver, ok := red.(interface{ SaveVault(string) error })
	if !ok {
		t.Fatal("redactor cannot persist a vault")
	}
	if err := saver.SaveVault(vaultPath); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), secret) {
		t.Fatalf("vault leaked the secret: %s", b)
	}
	if !strings.Contains(string(b), "credential:qiniu/main") {
		t.Fatalf("vault lost the origin label: %s", b)
	}
}

var (
	binOnce sync.Once
	binFast string
	binErr  error
)

func wfBinary(t *testing.T) string {
	t.Helper()
	binOnce.Do(func() {
		dir, err := os.MkdirTemp("", "wf-cred-e2e-")
		if err != nil {
			binErr = err
			return
		}
		out := filepath.Join(dir, "wf")
		cmd := exec.Command("go", "build", "-o", out, "../../cmd/wf")
		if b, err := cmd.CombinedOutput(); err != nil {
			binErr = &buildFailure{err: err, out: string(b)}
			return
		}
		binFast = out
	})
	if binErr != nil {
		t.Fatalf("build wf: %v", binErr)
	}
	return binFast
}

type buildFailure struct {
	err error
	out string
}

func (b *buildFailure) Error() string { return b.err.Error() + "\n" + b.out }

// AC-02 (e2e): the value reaches the transport but appears in no file the run
// writes and in no line it prints.
func TestE2ESecretNotInLogsOrSpillOrSession(t *testing.T) {
	secret := "sk-e2e-credential-must-not-persist-4b7c"
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(
		wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})))
	sb := wftestkit.NewSandbox(t)

	cfgPath := filepath.Join(sb.Config, "wf.toml")
	body := `[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = "` + p.BaseURL() + `"
model = "fake/model"
api_key = { credential = "fake/main" }
`
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	credPath := filepath.Join(sb.Config, "credentials.toml")
	store, err := wfcredentials.OpenFileStore(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Insert(context.Background(), "fake/main", secret); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "s1",
	}, sb, map[string]string{
		"WF_CONFIG":              cfgPath,
		"WF_SESSION_DIR":         filepath.Join(sb.Tmp, "sessions"),
		"WF_CREDENTIALS_PATH":    credPath,
		"WF_ASK_HEADLESS_POLICY": "no_response",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	if strings.Contains(res.Stdout, secret) || strings.Contains(res.Stderr, secret) {
		t.Fatal("the run printed the secret")
	}
	roots := []string{sb.Tmp, sb.Config, sb.Home}
	var scanned int
	for _, root := range roots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			if path == credPath {
				// The store is the one file allowed to hold the value.
				if info.Mode().Perm() != 0o600 {
					t.Fatalf("credential store mode = %o", info.Mode().Perm())
				}
				return nil
			}
			scanned++
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), secret) {
				t.Fatalf("%s contains the secret", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if scanned < 2 {
		t.Fatalf("scanned %d files; expected a session db at least", scanned)
	}
}
