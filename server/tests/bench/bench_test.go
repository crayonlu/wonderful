package bench_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"testing"
	"time"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/hub"
	"github.com/crayonlu/wonderful/server/store"
	"github.com/crayonlu/wonderful/server/transport"
)

func shortDir(t testing.TB) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "wfb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func sandbox(t testing.TB) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(dir, "credentials.toml"))
	t.Setenv("WF_USAGE_LEDGER", filepath.Join(dir, "usage.sqlite"))
	t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
	t.Setenv("WF_HOOKS_CONFIG", "")
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
}

func writeConfig(t testing.TB, modelURL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wf.toml")
	body := fmt.Sprintf(`[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = %q
model = "fake/model"
api_key_env = "WF_FAKE_KEY"

[approval]
mode = "yolo"
`, modelURL)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type benchServer struct {
	sock   string
	token  string
	cancel context.CancelFunc
}

func startServer(t testing.TB, cfg string) *benchServer {
	t.Helper()
	dir := shortDir(t)
	sock := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	ws, err := store.Open(filepath.Join(dir, "dashboard.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := app.New(app.Options{SessionDir: sessions, ConfigPath: cfg, DefaultModel: "fake/model",
		BinaryVersion: "0.1.0", Store: ws, InteractionTimeout: 5 * time.Second, DrainTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := transport.Listen(sock, "0.1.0", "bench-token")
	if err != nil {
		t.Fatal(err)
	}
	ts := transport.NewServer(ln, srv.Handle)
	ts.OnConnOpen = srv.HandleConnOpen
	ts.OnConnClose = srv.HandleConnClose
	ctx, cancel := context.WithCancel(context.Background())
	go ts.Serve(ctx)
	t.Cleanup(func() {
		cancel()
		ts.Close()
		ts.Wait()
		_ = ws.Close()
	})
	return &benchServer{sock: sock, token: "bench-token", cancel: cancel}
}

func (b *benchServer) dial(tb testing.TB) *transport.Conn {
	tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := transport.Dial(ctx, b.sock, b.token, nil)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { c.Close() })
	return c
}

func handshakeLatency(tb testing.TB, b *benchServer) time.Duration {
	tb.Helper()
	start := time.Now()
	c := b.dial(tb)
	c.Close()
	return time.Since(start)
}

func p95(samples []time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	cp := append([]time.Duration(nil), samples...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp))*0.95) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func BenchmarkHandshakeAndInitialize(b *testing.B) {
	sandbox(b)
	bSrv := startServer(b, "")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = handshakeLatency(b, bSrv)
	}
}

func BenchmarkRosterBroadcast100Sessions(b *testing.B) {
	h := hub.NewEventHub(10000, 2000)
	subs := make([]*hub.Subscription, 10)
	for i := range subs {
		subs[i] = h.Subscribe("s1", uint64(i))
	}
	payload := json.RawMessage(`{"upserted":[],"removed":[]}`)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 100; j++ {
			h.Publish("s1", "_com.wonderful/roster/changed", 1, payload, false)
		}
		for _, s := range subs {
			for s.Len() > 0 {
				_, _ = s.Recv(context.Background())
			}
		}
	}
}

// TestPerfBudgetsMet asserts handshake and roster fan-out gates.
func TestPerfBudgetsMet(t *testing.T) {
	sandbox(t)
	bSrv := startServer(t, "")
	var samples []time.Duration
	for i := 0; i < 20; i++ {
		samples = append(samples, handshakeLatency(t, bSrv))
	}
	if got := p95(samples); got > 50*time.Millisecond {
		t.Fatalf("handshake p95 = %v, gate 50ms (budget 20ms)", got)
	}
	t.Logf("handshake_p95=%v", p95(samples))

	// Roster fan-out: 100 events to 10 subscribers.
	h := hub.NewEventHub(10000, 2000)
	subs := make([]*hub.Subscription, 10)
	for i := range subs {
		subs[i] = h.Subscribe("s1", uint64(i))
	}
	payload := json.RawMessage(`{"upserted":[],"removed":[]}`)
	var fan []time.Duration
	for round := 0; round < 20; round++ {
		start := time.Now()
		for j := 0; j < 100; j++ {
			h.Publish("s1", "_com.wonderful/roster/changed", 1, payload, false)
		}
		for _, s := range subs {
			for s.Len() > 0 {
				_, _ = s.Recv(context.Background())
			}
		}
		fan = append(fan, time.Since(start))
	}
	if got := p95(fan); got > 20*time.Millisecond {
		t.Fatalf("roster fan-out p95 = %v for 100 events x 10 subs, gate 20ms (budget 5ms)", got)
	}
	t.Logf("roster_fanout_p95=%v", p95(fan))
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	sec := time.Duration(ru.Utime.Sec+ru.Stime.Sec) * time.Second
	usec := time.Duration(ru.Utime.Usec+ru.Stime.Usec) * time.Microsecond
	return sec + usec
}

// TestIdleSessionsNoBusyLoop: a resident session with no turn must not spin.
func TestIdleSessionsNoBusyLoop(t *testing.T) {
	sandbox(t)
	sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer sse.Close()
	cfg := writeConfig(t, sse.URL)
	bSrv := startServer(t, cfg)
	c := bSrv.dial(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, err := os.MkdirTemp("/tmp", "wfbws")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(ws)
	var created struct {
		SessionID string `json:"sessionId"`
	}
	res, perr, err := c.Call(ctx, "session/new", map[string]any{"cwd": ws})
	if err != nil || perr != nil {
		t.Fatalf("session/new: %v %+v", err, perr)
	}
	if err := json.Unmarshal(res, &created); err != nil || created.SessionID == "" {
		t.Fatalf("session/new response = %s", res)
	}
	c.Close()

	before := cpuTime()
	time.Sleep(time.Second)
	delta := cpuTime() - before
	if delta > 300*time.Millisecond {
		t.Fatalf("idle server burned %v CPU over 1s (gate 300ms, target <10ms)", delta)
	}
	t.Logf("idle_cpu_1s=%v", delta)
}
