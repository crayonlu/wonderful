package transport_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/transport"
)

func startEchoServer(t *testing.T, sock string) (*transport.Server, string) {
	t.Helper()
	l, err := transport.Listen(sock, "test-1", "secret-token")
	if err != nil {
		t.Fatal(err)
	}
	s := transport.NewServer(l, func(c *transport.Conn, m proto.Message) {
		if m.IsNotification() {
			return
		}
		_ = c.Respond(m.ID, map[string]any{"ok": true, "echoMethod": m.Method}, nil)
	})
	s.HandshakeTimeout = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	go s.Serve(ctx)
	t.Cleanup(func() {
		cancel()
		s.Close()
		s.Wait()
	})
	return s, l.TokenValue()
}

func TestSocketPermissionsAre0700And0600(t *testing.T) {
	dir := filepath.Join(shortDir(t), "srv")
	sock := filepath.Join(dir, "server.sock")
	l, err := transport.Listen(sock, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, p := range []string{dir} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s perm = %o, want 0700", p, fi.Mode().Perm())
		}
	}
	for _, p := range []string{sock, filepath.Join(dir, "auth-token"), filepath.Join(dir, "server.json")} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s perm = %o, want 0600", p, fi.Mode().Perm())
		}
	}
}

func TestTokenHandshakeRejectsInvalidToken(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s.sock")
	_, token := startEchoServer(t, sock)

	// 1. Wrong token: gets -32001 and connection is closed.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bad, err := transport.Dial(ctx, sock, "wrong-token", nil)
	if err == nil {
		bad.Close()
		t.Fatal("wrong token handshake succeeded")
	}

	// 2. Silent client exceeding handshake timeout: closed by server.
	raw, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	n, rerr := raw.Read(buf)
	if rerr == nil && n > 0 {
		// If an error frame was sent, a subsequent read must still reach EOF.
		_, rerr = raw.Read(buf)
	}
	if rerr == nil {
		t.Fatal("unauthenticated idle connection was not closed")
	}
	_ = raw.Close()

	// 3. Correct token works.
	good, err := transport.Dial(ctx, sock, token, nil)
	if err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	defer good.Close()
	_, rerrObj, err := good.Call(ctx, "_com.wonderful/roster/list", map[string]any{})
	if err != nil || rerrObj != nil {
		t.Fatalf("authenticated call failed: %v %v", err, rerrObj)
	}
}

func TestSingleLeaderFlockNeverTouchesSocket(t *testing.T) {
	dir := shortDir(t)
	sock := filepath.Join(dir, "server.sock")
	l, err := transport.Listen(sock, "v1", "tok")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fiBefore, _ := os.Stat(sock)
	var handled atomic.Int32
	s := transport.NewServer(l, func(c *transport.Conn, m proto.Message) {
		handled.Add(1)
		_ = c.Respond(m.ID, map[string]any{"alive": true}, nil)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Serve(ctx)
	defer s.Wait()
	defer s.Close()

	cli, err := transport.Dial(ctx, sock, "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	var wg sync.WaitGroup
	lockedFails := atomic.Int32{}
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			other, err := transport.Listen(sock, "other", "other")
			if errors.Is(err, transport.ErrAlreadyRunning) {
				lockedFails.Add(1)
				return
			}
			if err == nil {
				other.Close() // should never happen while flock held
			}
		}()
	}
	wg.Wait()
	if lockedFails.Load() != 10 {
		t.Fatalf("expected 10 flock rejections, got %d", lockedFails.Load())
	}
	// Existing service still works and socket inode unchanged.
	rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
	defer rcancel()
	if _, ro, err := cli.Call(rctx, "_com.wonderful/roster/list", map[string]any{}); err != nil || ro != nil {
		t.Fatalf("existing client interrupted: %v %v", err, ro)
	}
	if handled.Load() == 0 {
		t.Fatal("handler never invoked")
	}
	fiAfter, err := os.Stat(sock)
	if err != nil {
		t.Fatal("socket removed by losing contender")
	}
	if fiBefore.Sys().(*syscall.Stat_t).Ino != fiAfter.Sys().(*syscall.Stat_t).Ino {
		t.Fatal("socket inode replaced by losing contender")
	}
}

func TestStaleSocketCleanedOnStartup(t *testing.T) {
	sock := filepath.Join(shortDir(t), "stale.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("expected stale socket file to exist: %v", err)
	}
	l, err := transport.Listen(sock, "v1", "tok")
	if err != nil {
		t.Fatalf("stale socket not cleaned: %v", err)
	}
	l.Close()
}

func TestConcurrentFrameWritesNeverInterleave(t *testing.T) {
	pr, pw := net.Pipe()
	defer pr.Close()
	defer pw.Close()
	w := proto.NewSyncWriter(proto.NewLengthWriter(pw))
	r := proto.NewLengthReader(pr)
	defer r.Close()

	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				payload := map[string]any{
					"jsonrpc": "2.0", "id": g*1000 + i, "method": "session/prompt",
					"params": map[string]any{"g": g, "i": i, "blob": string(make([]byte, (g+1)*(i+1)))},
				}
				if err := w.WriteFrame(context.Background(), payload); err != nil {
					return
				}
			}
		}(g)
	}
	seen := map[string]bool{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for len(seen) < 400 {
			raw, err := r.ReadFrame(context.Background())
			if err != nil {
				return
			}
			var obj struct {
				ID     int `json:"id"`
				Params struct {
					G int `json:"g"`
					I int `json:"i"`
				} `json:"params"`
			}
			if json.Unmarshal(raw, &obj) != nil || obj.ID != obj.Params.G*1000+obj.Params.I {
				t.Errorf("interleaved/corrupted frame: %s", raw)
				return
			}
			seen[rawKey(obj.ID)] = true
		}
	}()
	wg.Wait()
	<-done
	if len(seen) != 400 {
		t.Fatalf("read %d frames, want 400", len(seen))
	}
}

func rawKey(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestServerCrashLeavesStaleLockRecoverable(t *testing.T) {
	if os.Getenv("WF_TEST_CRASH_HELPER") == "1" {
		l, err := transport.Listen(os.Getenv("WF_TEST_SOCK"), "v1", "tok")
		if err != nil {
			os.Exit(2)
		}
		_ = l
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	sock := filepath.Join(shortDir(t), "crash.sock")
	cmd := exec.Command(os.Args[0], "-test.run=TestServerCrashLeavesStaleLockRecoverable")
	cmd.Env = append(os.Environ(), "WF_TEST_CRASH_HELPER=1", "WF_TEST_SOCK="+sock)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Wait until socket file appears and is live.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			if c, err := net.DialTimeout("unix", sock, 100*time.Millisecond); err == nil {
				_ = c.Close()
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	// SIGKILL child without cleanup: lock is released by OS, stale socket remains.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("expected stale socket left by SIGKILL: %v", err)
	}
	l, err := transport.Listen(sock, "v2", "newtok")
	if err != nil {
		t.Fatalf("failed to recover after SIGKILL: %v", err)
	}
	l.Close()
}

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "wfs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}
