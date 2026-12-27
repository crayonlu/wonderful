package wfcli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func TestWFInitGeneratesValidConfigWithoutPlaintextSecrets(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-do-not-write-me")
	t.Setenv("WF_HOME", t.TempDir())
	t.Setenv("WF_CONFIG", "")
	path := filepath.Join(t.TempDir(), "config.toml")

	code, out, errs := run("init", "--non-interactive",
		"--provider", "openai", "--model", "gpt-4o",
		"--base-url", "https://api.example.test/v1",
		"--api-key-env", "OPENAI_API_KEY",
		"--output", path)
	if code != 0 {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errs)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %04o, want 0600", st.Mode().Perm())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "api_key_env = ") || !strings.Contains(string(body), "OPENAI_API_KEY") {
		t.Fatalf("missing api_key_env: %s", body)
	}
	if strings.Contains(string(body), "sk-do-not-write-me") || strings.Contains(string(body), `api_key = "`) {
		t.Fatalf("plaintext secret in generated config: %s", body)
	}
	cfg, err := wfprovider.LoadProviderConfig(path)
	if err != nil {
		t.Fatalf("LoadProviderConfig: %v\n%s", err, body)
	}
	if cfg.DefaultModel != "gpt-4o" {
		t.Fatalf("default_model = %q", cfg.DefaultModel)
	}
	spec, ok := cfg.Providers["openai"]
	if !ok || spec.Kind != "openai" || spec.APIKeyEnv != "OPENAI_API_KEY" || spec.BaseURL != "https://api.example.test/v1" {
		t.Fatalf("provider spec = %+v", spec)
	}
	if vcode, vout, verrs := run("config", "validate", "--config", path); vcode != 0 {
		t.Fatalf("config validate failed: code=%d out=%q errs=%q", vcode, vout, verrs)
	}

	// Refuse to overwrite an existing file unless --force is passed.
	code, _, errs = run("init", "--non-interactive", "--provider", "anthropic", "--output", path)
	if code == 0 || !strings.Contains(errs, "WF1009") {
		t.Fatalf("overwrite without --force: code=%d stderr=%q", code, errs)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(body) {
		t.Fatalf("existing config was modified without --force")
	}

	// --force replaces it and still validates through LoadProviderConfig.
	code, _, errs = run("init", "--non-interactive", "--provider", "anthropic", "--output", path, "--force")
	if code != 0 {
		t.Fatalf("force overwrite: code=%d stderr=%q", code, errs)
	}
	cfg, err = wfprovider.LoadProviderConfig(path)
	if err != nil || cfg.Providers["anthropic"].APIKeyEnv != "ANTHROPIC_API_KEY" {
		t.Fatalf("force overwrite config = %+v err=%v", cfg, err)
	}

	// Interactive prompts accept defaults from stdin.
	old := wfcli.Stdin
	defer func() { wfcli.Stdin = old }()
	wfcli.Stdin = strings.NewReader("deepseek\n\n\n\n")
	interactive := filepath.Join(t.TempDir(), "interactive.toml")
	code, _, errs = run("init", "--output", interactive)
	if code != 0 {
		t.Fatalf("interactive init: code=%d stderr=%q", code, errs)
	}
	cfg, err = wfprovider.LoadProviderConfig(interactive)
	if err != nil || cfg.Providers["deepseek"].Model != "deepseek-chat" {
		t.Fatalf("interactive config = %+v err=%v", cfg, err)
	}

	// Unknown kind and literal secrets are rejected.
	if code, _, errs := run("init", "--non-interactive", "--provider", "nope", "--output", path, "--force"); code == 0 || !strings.Contains(errs, "WF2006") {
		t.Fatalf("unknown provider: code=%d stderr=%q", code, errs)
	}
	if code, _, errs := run("init", "--non-interactive", "--api-key-env", "sk-literal", "--output", path, "--force"); code == 0 || !strings.Contains(errs, "WF1009") {
		t.Fatalf("literal secret: code=%d stderr=%q", code, errs)
	}
}

func TestWFInitInteractiveSelectsProviderAndModelByNumber(t *testing.T) {
	t.Setenv("WF_HOME", t.TempDir())
	t.Setenv("WF_CONFIG", "")
	t.Setenv("ANTHROPIC_API_KEY", "present-but-never-written")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("OLLAMA_HOST", "")

	old := wfcli.Stdin
	defer func() { wfcli.Stdin = old }()
	path := filepath.Join(t.TempDir(), "selected.toml")
	wfcli.Stdin = strings.NewReader("1\n1\n\n\n")
	code, out, errs := run("init", "--output", path)
	if code != 0 {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errs)
	}

	providerLines := initListLines(t, out, "Provider:")
	if len(providerLines) != len(wfprovider.Kinds()) {
		t.Fatalf("provider list has %d entries, want %d: %v", len(providerLines), len(wfprovider.Kinds()), providerLines)
	}
	wantTop := []string{
		"1) anthropic [detected] (default)",
		"2) openai",
		"3) deepseek",
		"4) google",
		"5) openrouter",
		"6) xai",
		"7) ollama",
	}
	for i, want := range wantTop {
		if got := strings.TrimSpace(providerLines[i]); got != want {
			t.Fatalf("provider line %d = %q, want %q", i+1, got, want)
		}
	}
	modelLines := initListLines(t, out, "Model:")
	if len(modelLines) < 1 || !strings.HasPrefix(strings.TrimSpace(modelLines[0]), "1) ") {
		t.Fatalf("missing numbered model list: %v", modelLines)
	}
	if strings.Contains(out, "or type a name") || strings.Contains(out, "Provider [") || strings.Contains(out, "Model [") {
		t.Fatalf("free-text prompt leaked into stdout: %q", out)
	}
	if !strings.Contains(out, "Select number [1]: ") {
		t.Fatalf("missing number selection prompt in stdout: %q", out)
	}
	wantModel := strings.TrimPrefix(strings.TrimSpace(modelLines[0]), "1) ")

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %04o, want 0600", st.Mode().Perm())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "present-but-never-written") {
		t.Fatalf("env value leaked into config: %s", body)
	}
	cfg, err := wfprovider.LoadProviderConfig(path)
	if err != nil {
		t.Fatalf("LoadProviderConfig: %v\n%s", err, body)
	}
	if cfg.DefaultModel != wantModel || cfg.Providers["anthropic"].Kind != "anthropic" ||
		cfg.Providers["anthropic"].Model != wantModel || cfg.Providers["anthropic"].APIKeyEnv != "ANTHROPIC_API_KEY" {
		t.Fatalf("selected config = %+v, want kind=anthropic model=%q env=ANTHROPIC_API_KEY", cfg, wantModel)
	}

	// Empty lines still accept the default provider and model; a kind name or a
	// custom model ID remain valid entries.
	custom := filepath.Join(t.TempDir(), "custom.toml")
	wfcli.Stdin = strings.NewReader("deepseek\nmy-custom-model-id\n\n\n")
	code, out, errs = run("init", "--output", custom)
	if code != 0 {
		t.Fatalf("custom selection: code=%d out=%q stderr=%q", code, out, errs)
	}
	cfg, err = wfprovider.LoadProviderConfig(custom)
	if err != nil || cfg.Providers["deepseek"].Model != "my-custom-model-id" {
		t.Fatalf("custom config = %+v err=%v", cfg, err)
	}

	defaultsPath := filepath.Join(t.TempDir(), "defaults.toml")
	wfcli.Stdin = strings.NewReader("\n\n\n\n")
	code, out, errs = run("init", "--output", defaultsPath)
	if code != 0 {
		t.Fatalf("empty-line defaults: code=%d out=%q stderr=%q", code, out, errs)
	}
	cfg, err = wfprovider.LoadProviderConfig(defaultsPath)
	if err != nil || cfg.Providers["anthropic"].Kind != "anthropic" {
		t.Fatalf("default config = %+v err=%v", cfg, err)
	}

	// Pasting a secret into the env-name prompt is rejected, never stored.
	secretPath := filepath.Join(t.TempDir(), "secret.toml")
	wfcli.Stdin = strings.NewReader("1\n1\n\nsk-pasted-secret\n")
	code, _, errs = run("init", "--output", secretPath)
	if code == 0 || !strings.Contains(errs, "WF1009") {
		t.Fatalf("pasted secret: code=%d stderr=%q", code, errs)
	}
	if _, err := os.Stat(secretPath); !os.IsNotExist(err) {
		t.Fatalf("config written despite pasted secret: err=%v", err)
	}
}

func initListLines(t *testing.T, out, marker string) []string {
	t.Helper()
	start := strings.Index(out, marker)
	if start < 0 {
		t.Fatalf("missing %q in stdout: %q", marker, out)
	}
	// Move past the header line so the numbered entries follow.
	headerEnd := strings.Index(out[start:], "\n")
	if headerEnd < 0 {
		t.Fatalf("missing numbered entries after %q: %q", marker, out)
	}
	start += headerEnd + 1
	var lines []string
	for _, line := range strings.Split(out[start:], "\n") {
		if !strings.HasPrefix(line, "  ") || !strings.Contains(line, ") ") {
			break
		}
		lines = append(lines, line)
	}
	return lines
}
