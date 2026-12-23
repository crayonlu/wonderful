package wfmcp_test

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

var nameRE = regexp.MustCompile(`^mcp__[A-Za-z0-9_]+$`)

// AC-01: names stay within 64 chars, keep a hash suffix when truncated, and are
// stable for the same pair.
func TestMcpName64CharHashSuffix(t *testing.T) {
	longServer := strings.Repeat("s", 50)
	longTool := strings.Repeat("t", 50)
	name := wfmcp.ToolName(longServer, longTool)
	if len(name) > 64 {
		t.Fatalf("name length = %d: %s", len(name), name)
	}
	if !nameRE.MatchString(name) {
		t.Fatalf("name has illegal characters: %s", name)
	}
	if name != wfmcp.ToolName(longServer, longTool) {
		t.Fatal("name is not stable")
	}
	other := wfmcp.ToolName(longServer, longTool[:49]+"u")
	if other == name {
		t.Fatalf("different pairs collided: %s", name)
	}
	short := wfmcp.ToolName("filesystem", "read_file")
	if short != "mcp__filesystem__read_file" {
		t.Fatalf("short name = %q", short)
	}
}

// AC-01: the pin identifier is reversible, including non-ASCII bytes and empty.
func TestIdentifierEncodeDecodeRoundtrip(t *testing.T) {
	cases := []string{"", "a", "a b", "mcp__srv__tool", "héllo", strings.Repeat("x", 100), "λ-λ"}
	for _, in := range cases {
		enc := wfmcp.EncodeID(in)
		got, err := wfmcp.DecodeID(enc)
		if err != nil {
			t.Fatalf("%q -> %q: %v", in, enc, err)
		}
		if got != in {
			t.Fatalf("%q round-tripped to %q (encoded %q)", in, got, enc)
		}
	}
	if _, err := wfmcp.DecodeID("not-an-id"); wfcore.CodeOf(err) != wfcore.WF6600 {
		t.Fatalf("bad id error = %v", err)
	}
}

// AC-01: servers that differ only by -/_ share a namespace and are rejected.
func TestNamespaceCollisionRejected(t *testing.T) {
	if err := wfmcp.ValidateServerNames([]string{"files", "files-2"}); err != nil {
		t.Fatalf("distinct names rejected: %v", err)
	}
	err := wfmcp.ValidateServerNames([]string{"a-b", "a_b"})
	if wfcore.CodeOf(err) != wfcore.WF6602 {
		t.Fatalf("collision error = %v, want WF6602", err)
	}
}

// AC-01 (property): distinct sanitized pairs never collide except by a 32-bit
// hash coincidence, which this fixed seed does not hit.
func TestProptestNoToolNameCollision(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	seen := map[string]string{}
	for i := 0; i < 500; i++ {
		server := randomName(rng, 1+rng.Intn(40))
		tool := randomName(rng, 1+rng.Intn(40))
		name := wfmcp.ToolName(server, tool)
		key := server + "\x00" + tool
		if prev, ok := seen[name]; ok && prev != key {
			// Two different pairs sharing a sanitized name is allowed only when
			// their sanitized forms are identical.
			if wfmcp.Sanitize(prev) != wfmcp.Sanitize(key) {
				t.Fatalf("collision %q: %q vs %q", name, prev, key)
			}
		}
		seen[name] = key
		if len(name) > 64 || !nameRE.MatchString(name) {
			t.Fatalf("bad name %q", name)
		}
	}
}

// AC-01 (property): encode/decode is a bijection for random identifiers.
func TestProptestIdentifierRoundtrip(t *testing.T) {
	rng := rand.New(rand.NewSource(13))
	for i := 0; i < 300; i++ {
		in := randomBytes(rng, rng.Intn(60))
		got, err := wfmcp.DecodeID(wfmcp.EncodeID(in))
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != in {
			t.Fatalf("%q -> %q", in, got)
		}
	}
}

func randomName(rng *rand.Rand, n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-."
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(alphabet[rng.Intn(len(alphabet))])
	}
	return b.String()
}

func randomBytes(rng *rand.Rand, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(byte(rng.Intn(256)))
	}
	return b.String()
}
