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
