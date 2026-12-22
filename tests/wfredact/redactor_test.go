package wfredact_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfredact"
	"github.com/crayonlu/wonderful/internal/wftool"
)

const secrets = `openai=sk-abcdefghijklmnopqrstuvwxyz012345
anthropic=sk-ant-abcdefghijklmnopqrstuvwxyz012345
aws=AKIAABCDEFGHIJKLMNOP
github=ghp_abcdefghijklmnopqrstuvwxyz0123456789ab
google=AIzaSyA1234567890abcdefghijklmnopqrstuv
slack=xoxb-1234567890-abcdefghijkl
`

// Each detector replaces its match and records only the kind.
func TestDetectsKinds(t *testing.T) {
	r := wfredact.New(true, nil)
	out := r.Redact(secrets)
	for _, kind := range []string{"openai_key", "anthropic_key", "aws_access_key", "github_token", "google_api_key", "slack_token"} {
		if !strings.Contains(out, "[REDACTED:"+kind+":0]") {
			t.Errorf("missing placeholder for %s in %s", kind, out)
		}
	}
	for _, plain := range []string{"sk-abcdefghijklmnopqrstuvwxyz012345", "AKIAABCDEFGHIJKLMNOP", "ghp_abcdefghijklmnopqrstuvwxyz0123456789ab"} {
		if strings.Contains(out, plain) {
			t.Errorf("plaintext survived: %s", plain)
		}
	}
	counts := r.Counts()
	if counts["openai_key"] != 1 || counts["aws_access_key"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
}

// Same secret keeps one placeholder; a different secret gets the next number.
func TestStablePlaceholders(t *testing.T) {
	r := wfredact.New(true, nil)
	placeholder := func(s string) string {
		i := strings.Index(s, "[REDACTED:")
		if i < 0 {
			return ""
		}
		return s[i:]
	}
	a := placeholder(r.Redact("key=sk-abcdefghijklmnopqrstuvwxyz012345"))
	b := placeholder(r.Redact("again sk-abcdefghijklmnopqrstuvwxyz012345"))
	if a != b {
		t.Fatalf("same secret changed placeholder: %q vs %q", a, b)
	}
	c := placeholder(r.Redact("other sk-zyxwvutsrqponmlkjihgfedcba987654"))
	if c == a {
		t.Fatal("different secrets share a placeholder")
	}
	if !strings.Contains(c, ":1]") {
		t.Fatalf("second secret numbering = %q", c)
	}
}

// Redacting an already-redacted string changes nothing.
func TestIdempotent(t *testing.T) {
	r := wfredact.New(true, nil)
	once := r.Redact(secrets)
	twice := r.Redact(once)
	if once != twice {
		t.Fatalf("not idempotent:\n%s\n%s", once, twice)
	}
}

// Restore returns the exact original text.
func TestRestoreRoundtrip(t *testing.T) {
	r := wfredact.New(true, nil)
	red := r.Redact(secrets)
	back, err := r.Restore(red)
	if err != nil {
		t.Fatal(err)
	}
	if back != secrets {
		t.Fatalf("restore = %q", back)
	}
}

// An unknown placeholder is a fail-closed error.
func TestRestoreUnknownIsWF6202(t *testing.T) {
	r := wfredact.New(true, nil)
	_, err := r.Restore("value [REDACTED:openai_key:7]")
	if wfcore.CodeOf(err) != wfcore.WF6202 {
		t.Fatalf("err = %v, want WF6202", err)
	}
}

// Counts never carry matched text.
func TestCountsNeverContainText(t *testing.T) {
	r := wfredact.New(true, nil)
	r.Redact(secrets)
	for kind, n := range r.Counts() {
		if strings.Contains(kind, "sk-") || n <= 0 {
			t.Fatalf("count entry = %q:%d", kind, n)
		}
	}
}

func TestDisabledIsIdentity(t *testing.T) {
	r := wfredact.New(false, nil)
	if r.Redact(secrets) != secrets {
		t.Fatal("disabled redactor changed text")
	}
	if !r.Disabled() {
		t.Fatal("Disabled() = false")
	}
}

func TestExtraEnvValues(t *testing.T) {
	r := wfredact.New(true, []string{"my-custom-secret-value"})
	out := r.Redact("token=my-custom-secret-value")
	if strings.Contains(out, "my-custom-secret-value") {
		t.Fatalf("env value survived: %s", out)
	}
	if !strings.Contains(out, "[REDACTED:env:0]") {
		t.Fatalf("out = %s", out)
	}
}

type leakTool struct{ err bool }

func (leakTool) Schema() json.RawMessage                              { return json.RawMessage(`{"type":"object"}`) }
func (leakTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelSafe }
func (leakTool) RequiresCapability() wfcore.CapabilityMask            { return 0 }
func (leakTool) IsReadOnly() bool                                     { return true }
func (leakTool) RequiresUserInteraction() bool                        { return false }
func (t leakTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	if t.err {
		return nil, &wfcore.WFError{Code: wfcore.WF3004, Op: "boom", Msg: "failed with sk-abcdefghijklmnopqrstuvwxyz012345"}
	}
	return &wfcore.ToolResult{Content: "output sk-abcdefghijklmnopqrstuvwxyz012345"}, nil
}

// The registry is the choke point for both results and error strings, and the
// shaper only ever sees redacted text.
func TestRegistryRedactsResultAndError(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool leakTool
	}{
		{"result", leakTool{}},
		{"error", leakTool{err: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var shaped string
			reg := wftool.New(wftool.Options{
				Shape: func(_ context.Context, r *wfcore.ToolResult) *wfcore.ToolResult {
					shaped = r.Content
					return r
				},
			})
			red := wfredact.New(true, nil)
			reg.SetRedactor(red.Redact)
			if err := reg.Register("leak", tc.tool); err != nil {
				t.Fatal(err)
			}
			res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
				{ID: "1", Name: "leak", Args: json.RawMessage(`{}`)},
			})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(res[0].Content, "sk-abcdefghijklmnopqrstuvwxyz012345") {
				t.Fatalf("plaintext in result: %s", res[0].Content)
			}
			if !strings.Contains(res[0].Content, "[REDACTED:openai_key:0]") {
				t.Fatalf("no placeholder in result: %s", res[0].Content)
			}
			if strings.Contains(shaped, "sk-abcdefghijklmnopqrstuvwxyz012345") {
				t.Fatalf("shaper saw plaintext: %s", shaped)
			}
		})
	}
}

// Disabling redaction is explicit and reports WF6201.
func TestDisabledWarningIsWF6201(t *testing.T) {
	off := false
	cfg := wfredact.Config{Enabled: &off}
	if err := cfg.Warning(); wfcore.CodeOf(err) != wfcore.WF6201 {
		t.Fatalf("warning = %v, want WF6201", err)
	}
	on := true
	if err := (wfredact.Config{Enabled: &on}).Warning(); err != nil {
		t.Fatalf("enabled config warned: %v", err)
	}
}

// BF-0504-ENTROPY: random key material without a vendor prefix is caught,
// while hex hashes and repeated words are not.
func TestEntropyDetector(t *testing.T) {
	secret := "Zx9Qm2Lp7Rt4Vb8Nw1Ks6Hd3Fj5Gc0Aa"
	r := wfredact.New(true, nil)
	out := r.Redact("token=" + secret)
	if strings.Contains(out, secret) || !strings.Contains(out, "[REDACTED:high_entropy:0]") {
		t.Fatalf("entropy secret survived: %s", out)
	}
	back, err := r.Restore(out)
	if err != nil || !strings.Contains(back, secret) {
		t.Fatalf("restore = %q, %v", back, err)
	}

	sha := strings.Repeat("ab12", 16) // 64 hex chars, entropy 4
	if got := r.Redact(sha); got != sha {
		t.Fatalf("hex hash was redacted: %s", got)
	}
	words := strings.Repeat("wonderful", 4)
	if got := r.Redact(words); got != words {
		t.Fatalf("low-entropy word was redacted: %s", got)
	}
	if twice := r.Redact(out); twice != out {
		t.Fatalf("entropy redaction not idempotent: %s", twice)
	}
}

// BF-0504-CROSSPROC: env-backed placeholders restore in a new process via the
// origin vault; the vault holds no secret.
func TestCrossProcessRestoreFromEnv(t *testing.T) {
	const value = "cross-process-secret-value"
	t.Setenv("WF_CROSS_SECRET", value)
	path := filepath.Join(t.TempDir(), "vault.json")
	r := wfredact.NewWithOrigins(true, map[string]string{value: "env:WF_CROSS_SECRET"})
	red := r.Redact("token=" + value)
	if err := r.SaveVault(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), value) {
		t.Fatal("vault persisted the secret")
	}
	next := wfredact.New(true, nil)
	if err := next.LoadVault(path); err != nil {
		t.Fatal(err)
	}
	back, err := next.Restore(red)
	if err != nil || !strings.Contains(back, value) {
		t.Fatalf("cross-process restore = %q, %v", back, err)
	}
	// A regex-only placeholder has no origin and stays fail-closed.
	if _, err := next.Restore("[REDACTED:openai_key:0]"); wfcore.CodeOf(err) != wfcore.WF6202 {
		t.Fatalf("unknown placeholder = %v", err)
	}
}
