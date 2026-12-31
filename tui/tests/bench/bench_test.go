package bench_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/throttle"
	"github.com/crayonlu/wonderful/tui/transcript"
)

func bigSession(n int) *reducer.SessionModel {
	sm := &reducer.SessionModel{SessionID: "big", FollowTail: true}
	for i := 0; i < n; i++ {
		switch i % 3 {
		case 0:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("a%d", i), Kind: reducer.EntryAssistantText, Text: fmt.Sprintf("assistant line %d with some wrapping text", i)})
		case 1:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("t%d", i), Kind: reducer.EntryToolCall, ToolCallID: fmt.Sprintf("tc%d", i), Title: fmt.Sprintf("tool %d", i), ToolStatus: "completed", RawOutput: fmt.Sprintf("out a %d\nout b %d", i, i)})
		default:
			sm.Entries = append(sm.Entries, reducer.Entry{ID: fmt.Sprintf("u%d", i), Kind: reducer.EntryUser, Text: fmt.Sprintf("user %d", i)})
		}
	}
	return sm
}

// TestPerfBudgetsMet asserts the TUI render budget: a warm-cache frame over
// 10k entries must stay under the gate threshold (budget 5ms + margin).
func TestPerfBudgetsMet(t *testing.T) {
	sm := bigSession(10000)
	cache := transcript.NewRenderCache()
	m := transcript.DetailModel{Title: "big", Info: "status", Transcript: sm, FollowTail: true, Cache: cache}
	// Warm the cache once.
	_ = transcript.RenderDetail(m, 120, 40, theme.Terminal())

	const runs = 50
	durations := make([]time.Duration, 0, runs)
	for i := 0; i < runs; i++ {
		start := time.Now()
		out := transcript.RenderDetail(m, 120, 40, theme.Terminal())
		d := time.Since(start)
		durations = append(durations, d)
		lines := strings.Split(out, "\n")
		if len(lines) != 40 {
			t.Fatalf("render produced %d lines", len(lines))
		}
		for _, l := range lines {
			if textutil.Width(l) > 120 {
				t.Fatalf("overwide line %q", l)
			}
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p95 := durations[(runs*95+99)/100-1]
	worst := durations[runs-1]
	gate := 20 * time.Millisecond * budgetScale
	if p95 > gate {
		t.Fatalf("10k-entry warm render P95 %v, gate is %v (budget 5ms)", p95, gate)
	}
	t.Logf("render_10k_p95=%v render_10k_worst=%v", p95, worst)
}

func TestHighThroughputDeltaLossless(t *testing.T) {
	const deltas = 50000
	const payload = "abcde"
	th := throttle.New(16 * time.Millisecond)
	st := reducer.NewState()
	now := time.Unix(0, 0)
	var flushed strings.Builder
	flushes := 0
	// Simulate ~100us between deltas (5s of stream at 10k deltas/s).
	for i := 0; i < deltas; i++ {
		th.Add(payload)
		st, _ = reducer.Reduce(st, reducer.ServerUpdateMsg{
			SessionID: "s1",
			Update:    json.RawMessage(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"abcde"}}`),
			Seq:       uint64(i + 1),
		})
		now = now.Add(100 * time.Microsecond)
		if th.Due(now) {
			flushed.WriteString(th.Flush(now))
			flushes++
		}
	}
	if th.Pending() != "" {
		flushed.WriteString(th.Flush(now))
		flushes++
	}
	if got, want := flushed.Len(), deltas*len(payload); got != want {
		t.Fatalf("flushed bytes = %d, want %d (delta loss)", got, want)
	}
	// The throttle must cap UI updates at the 60 FPS interval.
	elapsed := time.Duration(deltas) * 100 * time.Microsecond
	maxFlushes := int(elapsed/(16*time.Millisecond)) + 2
	if flushes > maxFlushes {
		t.Fatalf("throttle produced %d flushes, cap %d", flushes, maxFlushes)
	}
	// The reducer is lossless too.
	sm := st.Sessions["s1"]
	var text strings.Builder
	for _, e := range sm.Entries {
		text.WriteString(e.Text)
	}
	if got, want := text.Len(), deltas*len(payload); got != want {
		t.Fatalf("reducer text = %d bytes, want %d", got, want)
	}
}

func BenchmarkRenderDetail10kEntries(b *testing.B) {
	sm := bigSession(10000)
	cache := transcript.NewRenderCache()
	m := transcript.DetailModel{Title: "big", Info: "status", Transcript: sm, FollowTail: true, Cache: cache}
	_ = transcript.RenderDetail(m, 120, 40, theme.Terminal())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = transcript.RenderDetail(m, 120, 40, theme.Terminal())
	}
}

func TestBenchScriptProducesValidResultJSON(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "bench.json")
	cmd := exec.Command("bash", "scripts/bench-server-tui.sh", out)
	cmd.Dir = repoRoot
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bench script: %v\n%s", err, b)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		GitSHA  string             `json:"git_sha"`
		Host    map[string]any     `json:"host"`
		Suite   string             `json:"suite"`
		Metrics map[string]float64 `json:"metrics"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("decode bench json: %v\n%s", err, raw)
	}
	if res.GitSHA == "" || len(res.Host) == 0 || res.Suite == "" || len(res.Metrics) == 0 {
		t.Fatalf("bench json missing required fields: %s", raw)
	}
	for _, k := range []string{"render_10k_ns_op", "handshake_ns_op"} {
		if _, ok := res.Metrics[k]; !ok {
			t.Fatalf("metrics missing %q: %v", k, res.Metrics)
		}
	}
	_ = context.Background
}
