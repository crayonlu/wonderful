package wfcredentials_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcredentials"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// AC-01: a failed commit leaves the previous 0600 file byte-identical.
func TestAtomicWriteRollbackKeeps0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	s, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Insert(ctx, "qiniu/main", "sk-first-value"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, stage := range []string{"sync", "rename"} {
		t.Run(stage, func(t *testing.T) {
			s.FailWriteForTest(stage)
			err := s.Insert(ctx, "qiniu/second", "sk-second-value")
			if wfcore.CodeOf(err) != wfcore.WF6302 {
				t.Fatalf("insert error = %v, want WF6302", err)
			}
			s.FailWriteForTest("none")

			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatalf("file changed after a failed commit:\n%s", after)
			}
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("mode after rollback = %o, want 0600", fi.Mode().Perm())
			}
			if h, err := s.Resolve(ctx, "qiniu/main"); err != nil || h.Reveal() != "sk-first-value" {
				t.Fatalf("previous value lost: %v", err)
			}
			if _, err := s.Resolve(ctx, "qiniu/second"); wfcore.CodeOf(err) != wfcore.WF6300 {
				t.Fatalf("rolled-back key still resolves: %v", err)
			}
		})
	}
}

// AC-01: the read path repairs an external chmod before the value leaves.
func TestResolveRepairsLooseMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	s, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Insert(ctx, "qiniu/main", "sk-loose-value"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ctx, "qiniu/main"); err != nil {
		t.Fatal(err)
	}
	if wfcore.CodeOf(s.LastWarning()) != wfcore.WF6301 {
		t.Fatalf("warning = %v, want WF6301", s.LastWarning())
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode after resolve = %o, want 0600", fi.Mode().Perm())
	}
}

// AC-01: strict mode turns the startup repair into a hard error.
func TestStrictModeFailsClosedAtStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	if err := os.WriteFile(path, []byte("[refs]\n\"q\" = \"sk-strict-value\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := wfcredentials.OpenFileStoreWith(wfcredentials.Options{Path: path, Strict: true})
	if wfcore.CodeOf(err) != wfcore.WF6301 {
		t.Fatalf("strict open error = %v, want WF6301", err)
	}
	fi, statErr := os.Stat(path)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want repaired 0600", fi.Mode().Perm())
	}
	// The next start is clean: the assertion fired once.
	if _, err := wfcredentials.OpenFileStoreWith(wfcredentials.Options{Path: path, Strict: true}); err != nil {
		t.Fatalf("second strict open = %v", err)
	}
}

// AC-02: telemetry carries the ref and presence only.
func TestTelemetryRecordsRefAndPresenceOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	s, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []wfcore.CapabilityEvent
	s.Observer = func(ev wfcore.CapabilityEvent) { got = append(got, ev) }
	ctx := context.Background()
	if err := s.Insert(ctx, "qiniu/main", "sk-telemetry-value"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ctx, "qiniu/main"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ctx, "qiniu/absent"); wfcore.CodeOf(err) != wfcore.WF6300 {
		t.Fatalf("want WF6300, got %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("events = %d, want 2", len(got))
	}
	first, ok := got[0].(wfcore.CredentialResolved)
	if !ok {
		t.Fatalf("event type = %T", got[0])
	}
	if first.Ref != "qiniu/main" || !first.Present {
		t.Fatalf("event = %+v", first)
	}
	second := got[1].(wfcore.CredentialResolved)
	if second.Ref != "qiniu/absent" || second.Present {
		t.Fatalf("event = %+v", second)
	}
	// The event type cannot grow a value field without failing here.
	rt := reflect.TypeOf(wfcore.CredentialResolved{})
	for i := 0; i < rt.NumField(); i++ {
		name := rt.Field(i).Name
		if name != "Ref" && name != "Present" {
			t.Fatalf("CredentialResolved gained field %q; telemetry must stay ref+presence", name)
		}
	}
	if strings.Contains(fmt.Sprint(first), "sk-telemetry-value") {
		t.Fatal("event formatted the secret")
	}
}

// AC-02: config files and dumps carry the ref, never the value.
func TestConfigContainsOnlyRefs(t *testing.T) {
	dir := t.TempDir()
	secret := "sk-config-must-never-hold-this-9f2a"
	cfgPath := filepath.Join(dir, "wf.toml")
	body := fmt.Sprintf(`[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "m/one"

[plugins.options.provider.goai.providers.q]
kind = "openai"
model = "m/one"
api_key = { credential = "qiniu/main" }

[plugins.options.redact]
vault_path = %q
`, filepath.Join(dir, "vault.json"))
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	credPath := filepath.Join(dir, "credentials.toml")
	s, err := wfcredentials.OpenFileStore(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Insert(context.Background(), "qiniu/main", secret); err != nil {
		t.Fatal(err)
	}

	pc, err := wfprovider.LoadProviderConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dump, err := json.Marshal(pc.DumpRedacted())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dump), secret) {
		t.Fatalf("provider dump leaked the secret: %s", dump)
	}
	if !strings.Contains(string(dump), "qiniu/main") {
		t.Fatalf("provider dump lost the ref: %s", dump)
	}

	merged, err := wfconfig.Load(wfconfig.Options{
		Home: dir, Cwd: dir, Env: map[string]string{}, TrustProject: true,
		UserFile: cfgPath, SkipManaged: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	layers, err := wfconfig.Dump(merged)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(layers), secret) {
		t.Fatalf("layers dump leaked the secret: %s", layers)
	}
}

// AC-02 (property): no serialization of the config can contain a stored value.
func TestProptestNoSecretInSerializedConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "wf.toml")
	body := `[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "m/one"

[plugins.options.provider.goai.providers.q]
kind = "openai"
model = "m/one"
api_key = { credential = "qiniu/main" }
`
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	pc, err := wfprovider.LoadProviderConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfcredentials.OpenFileStore(filepath.Join(dir, "credentials.toml"))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		buf := make([]byte, 24)
		for j := range buf {
			buf[j] = byte('a' + rng.Intn(26))
		}
		secret := "sk-" + string(buf)
		if err := s.Insert(context.Background(), "qiniu/main", secret); err != nil {
			t.Fatal(err)
		}
		dump, err := json.Marshal(pc.DumpRedacted())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(dump), secret) {
			t.Fatalf("iteration %d: dump leaked %q", i, secret)
		}
	}
}

// AC-02: a literal api_key in config is rejected outright.
func TestLiteralKeyInConfigIsWF6303(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "wf.toml")
	body := `[plugins.options.provider.goai]
default_wire = "openai-completions"

[plugins.options.provider.goai.providers.q]
model = "m/one"
api_key = "sk-literal-value-that-should-be-refused"
`
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := wfprovider.LoadProviderConfig(cfgPath); wfcore.CodeOf(err) != wfcore.WF6303 {
		t.Fatalf("error = %v, want WF6303", err)
	}
}

func BenchmarkResolve(b *testing.B) {
	path := filepath.Join(b.TempDir(), "credentials.toml")
	s, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Insert(ctx, "qiniu/main", "sk-bench-value-0123456789"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Resolve(ctx, "qiniu/main"); err != nil {
			b.Fatal(err)
		}
	}
}
