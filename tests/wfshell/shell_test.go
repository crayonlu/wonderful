package wfshell_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfshell"
)

func newService(t *testing.T, cfg wfshell.Config) *wfshell.Service {
	t.Helper()
	s, err := wfshell.New(t.TempDir(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAutoBackgroundThenWaitJob(t *testing.T) {
	s := newService(t, wfshell.Config{ForegroundBudget: 50 * time.Millisecond})
	out, err := s.Run(context.Background(), wfshell.ShellReq{Command: "sleep 1; echo done"})
	if err != nil {
		t.Fatal(err)
	}
	bg, ok := out.(*wfshell.Backgrounded)
	if !ok {
		t.Fatalf("out = %T, want Backgrounded", out)
	}
	res, err := s.WaitJob(context.Background(), bg.JobID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output.Text, "done") {
		t.Fatalf("output = %q", res.Output.Text)
	}
}

func TestHardTimeoutKillsCommand(t *testing.T) {
	s := newService(t, wfshell.Config{})
	start := time.Now()
	out, err := s.Run(context.Background(), wfshell.ShellReq{Command: "sleep 5", TimeoutS: u64(1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(*wfshell.TimedOut); !ok {
		t.Fatalf("out = %T, want TimedOut", out)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("timeout took %v", time.Since(start))
	}
}

func TestOutputTruncationAndSpill(t *testing.T) {
	s := newService(t, wfshell.Config{MaxOutputBytes: 1000, HeadBytes: 400})
	out, err := s.Run(context.Background(), wfshell.ShellReq{
		Command: `python3 -c 'print("x"*30000, end="")'`,
	})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := out.(*wfshell.Completed)
	if !ok {
		t.Fatalf("out = %T", out)
	}
	if !c.Output.Truncated || c.Output.SpillPath == "" {
		t.Fatalf("not truncated/spilled: %+v", c.Output)
	}
	if !filepath.IsAbs(c.Output.SpillPath) {
		t.Fatalf("spill path not absolute: %s", c.Output.SpillPath)
	}
	fi, err := os.Stat(c.Output.SpillPath)
	if err != nil || fi.Size() < 30000 {
		t.Fatalf("spill file: %v size=%d", err, fi.Size())
	}
	if len(c.Output.Text) > 2000 {
		t.Fatalf("model output too large: %d", len(c.Output.Text))
	}
}

func TestCwdOutsideWorkspace(t *testing.T) {
	s := newService(t, wfshell.Config{})
	cwd := "../outside"
	_, err := s.Run(context.Background(), wfshell.ShellReq{Command: "true", Cwd: &cwd})
	if wfcore.CodeOf(err) != wfcore.WF3305 {
		t.Fatalf("want WF3305, got %v", err)
	}
}

func TestJobTableNeverEvictsRunning(t *testing.T) {
	s := newService(t, wfshell.Config{MaxJobs: 2})
	var ids []wfshell.JobID
	for i := 0; i < 3; i++ {
		out, err := s.Run(context.Background(), wfshell.ShellReq{Command: "sleep 2", Background: true})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, out.(*wfshell.Backgrounded).JobID)
	}
	if len(s.Jobs()) != 3 {
		t.Fatalf("jobs = %d, want 3 (running jobs never evicted)", len(s.Jobs()))
	}
	for _, id := range ids {
		if _, err := s.StopJob(id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWaitDelayPreventsPipeHang(t *testing.T) {
	s := newService(t, wfshell.Config{ForegroundBudget: time.Second, WaitDelay: 200 * time.Millisecond})
	start := time.Now()
	out, err := s.Run(context.Background(), wfshell.ShellReq{Command: "sleep 5 & exit 0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(*wfshell.Completed); !ok {
		t.Fatalf("out = %T", out)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("pipe hang: %v", time.Since(start))
	}
}

func u64(v uint64) *uint64 { return &v }

func TestStopJobKillsProcessGroup(t *testing.T) {
	s := newService(t, wfshell.Config{Grace: 200 * time.Millisecond})
	out, err := s.Run(context.Background(), wfshell.ShellReq{Command: "sleep 30 & echo $! > child.pid; wait", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	bg := out.(*wfshell.Backgrounded)
	var child int
	for i := 0; i < 100; i++ {
		if b, err := os.ReadFile(filepath.Join(s.Root(), "child.pid")); err == nil {
			if _, err := fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &child); err == nil && child > 0 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if child <= 0 {
		t.Fatal("child pid not recorded")
	}
	if _, err := s.StopJob(bg.JobID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := syscall.Kill(child, 0); err == nil {
		t.Fatalf("child %d still alive after group kill", child)
	} else if err != syscall.ESRCH {
		t.Fatalf("kill(0) err = %v (want ESRCH)", err)
	}
}
