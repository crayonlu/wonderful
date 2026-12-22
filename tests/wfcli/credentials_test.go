package wfcli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
)

func setCredStdin(t *testing.T, s string) {
	t.Helper()
	prev := wfcli.Stdin
	wfcli.Stdin = strings.NewReader(s)
	t.Cleanup(func() { wfcli.Stdin = prev })
}

// AC-05: values enter through stdin and are never echoed; list shows refs only.
func TestCredentialsCLIAddListRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.toml")
	t.Setenv("WF_CREDENTIALS_PATH", path)
	t.Setenv("WF_CONFIG", "")
	t.Setenv("WF_CREDENTIALS_STRICT", "")
	t.Setenv("WF_CREDENTIALS_ENV_FALLBACK", "")

	secret := "sk-cli-value-never-printed-5e9b"
	setCredStdin(t, secret+"\n")
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"credentials", "add", "qiniu/main"}, &out, &errb); code != 0 {
		t.Fatalf("add code = %d, stderr = %s", code, errb.String())
	}
	if strings.Contains(out.String(), secret) || strings.Contains(errb.String(), secret) {
		t.Fatal("add echoed the value")
	}
	if !strings.Contains(out.String(), "qiniu/main") {
		t.Fatalf("add output = %q", out.String())
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), secret) {
		t.Fatal("value was not stored")
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", fi.Mode().Perm())
	}

	out.Reset()
	errb.Reset()
	if code := wfcli.Run([]string{"credentials", "list"}, &out, &errb); code != 0 {
		t.Fatalf("list code = %d, stderr = %s", code, errb.String())
	}
	if strings.Contains(out.String(), secret) {
		t.Fatal("list printed the value")
	}
	if strings.TrimSpace(out.String()) != "qiniu/main" {
		t.Fatalf("list = %q", out.String())
	}

	out.Reset()
	errb.Reset()
	if code := wfcli.Run([]string{"credentials", "check"}, &out, &errb); code != 0 {
		t.Fatalf("check code = %d, stderr = %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "mode=0600") {
		t.Fatalf("check = %q", out.String())
	}

	out.Reset()
	errb.Reset()
	if code := wfcli.Run([]string{"credentials", "remove", "qiniu/main"}, &out, &errb); code != 0 {
		t.Fatalf("remove code = %d, stderr = %s", code, errb.String())
	}
	out.Reset()
	if code := wfcli.Run([]string{"credentials", "list"}, &out, &errb); code != 0 {
		t.Fatalf("list code = %d", code)
	}
	if strings.TrimSpace(out.String()) != "" {
		t.Fatalf("list after remove = %q", out.String())
	}
}

// AC-05: an empty stdin is refused instead of writing an empty credential.
func TestCredentialsCLIRejectsEmptyValue(t *testing.T) {
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(t.TempDir(), "credentials.toml"))
	t.Setenv("WF_CONFIG", "")
	setCredStdin(t, "\n")
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"credentials", "add", "qiniu/main"}, &out, &errb); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if _, err := os.Stat(os.Getenv("WF_CREDENTIALS_PATH")); !os.IsNotExist(err) {
		t.Fatalf("empty value still wrote a file: %v", err)
	}
}
