// wf-server is the wonderful C/S daemon entry point (issues 0811–0818).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/store"
	"github.com/crayonlu/wonderful/server/transport"
)

func main() {
	// The daemon runs the same plugin graph as `wf` and lets in-process
	// subagents start nested headless runs.
	wfcli.HeadlessRun = wfrun.Run
	var (
		sock        = flag.String("socket", os.Getenv("WF_SERVER_SOCKET"), "Unix socket path")
		sessDir     = flag.String("session-dir", os.Getenv("WF_SESSION_DIR"), "Directory for durable session DBs")
		cfg         = flag.String("config", os.Getenv("WF_CONFIG"), "Base wf TOML config path")
		model       = flag.String("model", "", "Default model id")
		binVersion  = flag.String("binary-version", "0.1.0", "Binary version reported at handshake")
		relayOnDem  = flag.Bool("relay-on-demand", false, "Exit when idle and clientless (on-demand spawn mode)")
		idleTimeout = flag.Duration("idle-timeout", 0, "Idle session unload timeout (0 = never unload)")
	)
	flag.Parse()
	if *sessDir == "" {
		home, _ := os.UserHomeDir()
		*sessDir = filepath.Join(home, ".wonderful", "sessions")
	}
	if err := os.MkdirAll(*sessDir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "wf-server:", err)
		os.Exit(1)
	}
	_, sockPath, _ := transport.DefaultPaths(*sock)
	dir := filepath.Dir(sockPath)
	l, err := transport.Listen(sockPath, *binVersion, "")
	if err != nil {
		// Another live server holds flock: never touch its socket.
		fmt.Fprintln(os.Stderr, "wf-server:", err)
		os.Exit(2)
	}

	wsPath := filepath.Join(dir, "dashboard.db")
	wsStore, err := store.Open(wsPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wf-server: dashboard store:", err)
		_ = l.Close()
		os.Exit(1)
	}

	srv, err := app.New(app.Options{
		SessionDir: *sessDir, ConfigPath: *cfg, DefaultModel: *model,
		BinaryVersion: *binVersion, Store: wsStore, IdleTimeout: *idleTimeout,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "wf-server:", err)
		_ = l.Close()
		_ = wsStore.Close()
		os.Exit(1)
	}

	ctx, stopSig := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stopSig()

	ts := transport.NewServer(l, srv.Handle)
	ts.OnConnOpen = srv.HandleConnOpen
	ts.OnConnClose = srv.HandleConnClose

	go func() {
		<-srv.ShutdownDone
		ts.Close()
		_ = wsStore.Close()
	}()
	go srv.RunIdleReaper(ctx)

	// For --relay-on-demand, exit cleanly after 60s with zero client connections
	// and zero active turns (only when started via ConnectOrSpawn with flag).
	go func() {
		if !*relayOnDem {
			return
		}
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		idleSince := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if srv.Registry().ActiveCount() == 0 {
					if idleSince.IsZero() {
						idleSince = now
					} else if now.Sub(idleSince) >= 60*time.Second {
						ts.Close()
						_ = wsStore.Close()
						os.Exit(0)
					}
				} else {
					idleSince = time.Time{}
				}
			}
		}
	}()

	ts.Serve(ctx)
	_ = wsStore.Close()
}
