package wfcli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfigFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConfigDumpRedactsCredential(t *testing.T) {
	p := writeConfigFile(t, `
[plugins.options.provider.goai]
default_wire = "openai-completions"

[plugins.options.provider.goai.providers.qiniu]
kind = "openai"
base_url = "https://api.example.test/v1"
model = "qiniu/conatus-free"
api_key = { credential = "qiniu/main" }
`)
	code, out, errs := run("config", "dump", "--json", "--config", p)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if !strings.Contains(out, `"qiniu/main"`) || strings.Contains(out, "sk-") {
		t.Fatalf("dump wrong: %s", out)
	}
}

func TestConfigValidateRejectsLiteralSecret(t *testing.T) {
	p := writeConfigFile(t, `
[plugins.options.provider.goai.providers.qiniu]
kind = "openai"
model = "qiniu/conatus-free"
api_key = "sk-literal-secret"
`)
	code, _, errs := run("config", "validate", "--config", p)
	if code != 1 || !strings.Contains(errs, "WF6303") || strings.Contains(errs, "sk-literal-secret") {
		t.Fatalf("code=%d stderr=%q", code, errs)
	}
}
