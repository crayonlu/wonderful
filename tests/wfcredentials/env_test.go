package wfcredentials_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcredentials"
)

func TestSecretHandleNeverFormatsPlaintext(t *testing.T) {
	h := wfcore.NewSecretHandle("qiniu/main", "sk-super-secret")
	for _, s := range []string{
		fmt.Sprintf("%v", h),
		fmt.Sprintf("%+v", h),
		fmt.Sprintf("%s", h),
		fmt.Sprintf("%#v", h),
		h.String(),
		h.GoString(),
	} {
		if strings.Contains(s, "sk-super-secret") {
			t.Fatalf("secret leaked through fmt: %q", s)
		}
		if s != "[REDACTED:credential:1]" && !strings.Contains(s, "[REDACTED:credential:") {
			t.Fatalf("missing redaction marker: %q", s)
		}
	}
	if h.Reveal() != "sk-super-secret" {
		t.Fatal("Reveal should return plaintext for the transport only")
	}
}

func TestEnvStoreResolve(t *testing.T) {
	s := &wfcredentials.EnvStore{Lookup: func(k string) (string, bool) {
		if k == "WF_CREDENTIAL_QINIU_MAIN" {
			return "sk-env", true
		}
		return "", false
	}}
	h, err := s.Resolve(context.Background(), "qiniu/main")
	if err != nil {
		t.Fatal(err)
	}
	if h.Reveal() != "sk-env" || h.Ref() != "qiniu/main" {
		t.Fatalf("bad handle: ref=%s", h.Ref())
	}
	if _, err := s.Resolve(context.Background(), "missing/ref"); wfcore.CodeOf(err) != wfcore.WF6300 {
		t.Fatalf("want WF6300, got %v", err)
	}
}

func TestEnvNameMapping(t *testing.T) {
	if got := wfcredentials.EnvName("qiniu/main"); got != "WF_CREDENTIAL_QINIU_MAIN" {
		t.Fatalf("mapping = %s", got)
	}
	if got := wfcredentials.EnvName("env:WF_LIVE_API_KEY"); got != "WF_LIVE_API_KEY" {
		t.Fatalf("escape mapping = %s", got)
	}
}
