package wfrelease_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Release engineering tests for issue 1001 / D9.4: pinned toolchain, static
// binary, reproducible double build, checksums + Ed25519 signature, and
// tag/release-notes discipline.

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func runIn(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-mod=readonly",
		"GOTOOLCHAIN=local", "SOURCE_DATE_EPOCH=1700000000")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func buildReleaseBinary(t *testing.T, out string, version string) string {
	t.Helper()
	root := repoRoot(t)
	ldflags := "-s -w -buildid="
	if version != "" {
		ldflags += " -X github.com/crayonlu/wonderful/internal/wf.Version=" + version
	}
	runIn(t, root, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags="+ldflags, "-o", out, "./cmd/wf")
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestToolchainPinned(t *testing.T) {
	root := repoRoot(t)
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gomod), "go 1.27\n") || !strings.Contains(string(gomod), "toolchain go1.27.5") {
		t.Fatalf("go.mod does not pin the 1.27.5 toolchain")
	}
	ci, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ci), `go-version: "1.27.5"`) || !strings.Contains(string(ci), "GOTOOLCHAIN=local") {
		t.Fatalf("CI does not pin and enforce the local 1.27.5 toolchain")
	}
	if got := strings.TrimSpace(runIn(t, root, "go", "version")); !strings.Contains(got, "go1.27.5") {
		t.Fatalf("go version = %q, want go1.27.5", got)
	}
}

func TestReleaseProfileIsReproducible(t *testing.T) {
	dir := t.TempDir()
	a := buildReleaseBinary(t, filepath.Join(dir, "a"), "v1.2.3")
	b := buildReleaseBinary(t, filepath.Join(dir, "b"), "v1.2.3")
	if a != b {
		t.Fatalf("two independent builds differ: %s vs %s", a, b)
	}
	// The injected version must actually reach `wf version`.
	out := runIn(t, dir, filepath.Join(dir, "a"), "version")
	if strings.TrimSpace(out) != "wf v1.2.3" {
		t.Fatalf("wf version = %q, want 'wf v1.2.3'", out)
	}
}

func TestReleaseBinaryIsStatic(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "wf-static")
	buildReleaseBinary(t, bin, "")
	switch runtime.GOOS {
	case "linux":
		cmd := exec.Command("ldd", bin)
		out, err := cmd.CombinedOutput()
		// ldd exits 1 on static binaries while printing "not a dynamic executable".
		if !strings.Contains(string(out), "not a dynamic executable") {
			t.Fatalf("ldd: %v\n%s", err, out)
		}
	case "darwin":
		out := runIn(t, t.TempDir(), "otool", "-L", bin)
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if !strings.Contains(line, ".dylib") && !strings.Contains(line, ".framework") {
				continue
			}
			if !strings.HasPrefix(line, "/usr/lib/") && !strings.HasPrefix(line, "/System/Library/") {
				t.Fatalf("external dynamic dependency: %s", line)
			}
		}
	}
}

func TestChecksumsAndSignature(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	pub, key := filepath.Join(dir, "pub"), filepath.Join(dir, "key")
	sums, sig := filepath.Join(dir, "SHA256SUMS"), filepath.Join(dir, "SHA256SUMS.sig")
	runIn(t, root, "go", "run", "./cmd/wfsign", "gen-key", "-pub", pub, "-key", key)
	if b, err := os.ReadFile(key); err != nil || len(strings.TrimSpace(string(b))) != 128 {
		t.Fatalf("private key not 64 hex bytes: %v", err)
	}
	if err := os.WriteFile(sums, []byte("abc123  wf-v1.2.3-linux-amd64\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runIn(t, root, "go", "run", "./cmd/wfsign", "sign", "-key", key, "-file", sums, "-sig", sig)
	runIn(t, root, "go", "run", "./cmd/wfsign", "verify", "-pub", pub, "-file", sums, "-sig", sig)
	// A tampered checksum file must fail verification.
	if err := os.WriteFile(sums, []byte("def456  wf-v1.2.3-linux-amd64\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", "./cmd/wfsign", "verify", "-pub", pub, "-file", sums, "-sig", sig)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("tampered SHA256SUMS verified: %s", out)
	}
}

func TestTagAndReleaseNotes(t *testing.T) {
	root := repoRoot(t)
	notes, err := os.ReadFile(filepath.Join(root, "RELEASE_NOTES.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(notes), "## v0.0.0") {
		t.Fatal("RELEASE_NOTES.md missing bootstrap version section")
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "release.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RELEASE_NOTES.md", "git describe --tags --exact-match", "SHA256SUMS", "wfsign", "-trimpath"} {
		if !strings.Contains(string(script), want) {
			t.Fatalf("scripts/release.sh missing %q", want)
		}
	}
}
