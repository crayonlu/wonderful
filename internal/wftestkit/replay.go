package wftestkit

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Replay compares a normalized transcript with a checked-in golden file.
// Set E2E_UPDATE=1 to rewrite the goldens.
type Replay struct {
	// Dir is the golden root, normally tests/testdata/replays.
	Dir string
}

var (
	reIDs = regexp.MustCompile(`"(session_id|request_id|turn_id|conversation_id|task_id|submission_id)":\s*"[^"]*"`)
	reTS  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})?`)
	reDur = regexp.MustCompile(`"(duration_ms|latency_ms|elapsed_ms|ttft_ms)":\s*-?\d+`)
	reTmp = regexp.MustCompile(`(?:/var/folders|/tmp|/private/var/folders)/[^\s"]+`)
)

// Normalize scrubs the values that legitimately vary between runs: generated
// ids, timestamps, durations, and temp paths.
func Normalize(b []byte) []byte {
	s := string(b)
	s = reIDs.ReplaceAllString(s, `"$1":"<id>"`)
	s = reTS.ReplaceAllString(s, "<ts>")
	s = reDur.ReplaceAllString(s, `"$1":<ms>`)
	s = reTmp.ReplaceAllString(s, "<path>")
	return []byte(s)
}

// Compare asserts got (already normalized) equals the golden for scenario.
func (r Replay) Compare(t testing.TB, scenario string, got []byte) {
	t.Helper()
	path := filepath.Join(r.Dir, scenario)
	if os.Getenv("E2E_UPDATE") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("replay mkdir: %v", err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("replay write: %v", err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("replay golden %s missing (run E2E_UPDATE=1 to create): %v", scenario, err)
	}
	if bytes.Equal(want, got) {
		return
	}
	t.Fatalf("replay %s mismatch:\n%s", scenario, diffLines(string(want), string(got)))
}

// Read returns a golden without comparing.
func (r Replay) Read(t testing.TB, scenario string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, scenario))
	if err != nil {
		t.Fatalf("replay golden %s: %v", scenario, err)
	}
	return b
}

func diffLines(want, got string) string {
	w := strings.Split(want, "\n")
	g := strings.Split(got, "\n")
	var b strings.Builder
	for i := 0; i < len(w) || i < len(g); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl == gl {
			continue
		}
		fmt.Fprintf(&b, "line %d:\n  want: %s\n  got:  %s\n", i+1, wl, gl)
		if b.Len() > 2000 {
			b.WriteString("...\n")
			break
		}
	}
	return b.String()
}
