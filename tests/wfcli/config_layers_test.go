package wfcli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
)

func TestConfigLayersValidateAndGet(t *testing.T) {
	p := filepath.Join(t.TempDir(), "layer.toml")
	if err := os.WriteFile(p, []byte("[plugins]\npreset = \"headless\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"config", "layers", "validate", "--file", p, "--json"}, &out, &errb); code != 0 {
		t.Fatalf("validate exit %d: %s", code, errb.String())
	}
	out.Reset()
	if code := wfcli.Run([]string{"config", "layers", "get", "plugins.preset", "--file", p}, &out, &errb); code != 0 {
		t.Fatalf("get exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "headless") || !strings.Contains(out.String(), "source=user") {
		t.Fatalf("get output = %s", out.String())
	}
}

func TestConfigLayersUnknownKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.toml")
	if err := os.WriteFile(p, []byte("[plugins]\nbogus = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"config", "layers", "validate", "--file", p}, &out, &errb); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "WF1008") {
		t.Fatalf("stderr = %s", errb.String())
	}
}
