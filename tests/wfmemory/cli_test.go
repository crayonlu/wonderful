package wfmemory_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfmemory"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

var (
	buildOnce sync.Once
	binPath   string
	binErr    error
)

func wfBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "wf-memory-e2e-")
		if err != nil {
			binErr = err
			return
		}
		out := filepath.Join(dir, "wf")
		cmd := exec.Command("go", "build", "-o", out, "../../cmd/wf")
		if b, err := cmd.CombinedOutput(); err != nil {
			binErr = &buildFailure{err: err, out: string(b)}
			return
		}
		binPath = out
	})
	if binErr != nil {
		t.Fatalf("build wf: %v", binErr)
	}
	return binPath
}

type buildFailure struct {
	err error
	out string
}

func (b *buildFailure) Error() string { return b.err.Error() + "\n" + b.out }

func loadRoot(root string) wfmemory.Config {
	cfg := wfmemory.DefaultConfig()
	cfg.Root = root
	return cfg
}

func openAt(t *testing.T, cfg wfmemory.Config) (*wfmemory.Store, error) {
	t.Helper()
	return wfmemory.Open(cfg)
}

func proposal(text string) wfmemory.Proposal {
	return wfmemory.Proposal{Scope: wfmemory.ScopeUser, Action: wfmemory.ActionAdd, Text: text}
}

// runWF executes one memory subcommand in its own process.
func runWF(t *testing.T, root string, args ...string) string {
	t.Helper()
	sb := wftestkit.NewSandbox(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), append([]string{"memory"}, args...), sb, map[string]string{
		"WF_MEMORY_ROOT": root,
		"WF_CONFIG":      "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("wf memory %v: exit %d\n%s", args, res.ExitCode, res.Stderr)
	}
	return res.Stdout
}

// AC-4: a write in one process is readable and searchable from another, and
// survives a reindex.
func TestCrossProcessAddReadSearch(t *testing.T) {
	root := t.TempDir()
	rel := strings.TrimSpace(runWF(t, root, "add", "cross process fact about narwhals"))
	if rel == "" {
		t.Fatal("add printed no path")
	}
	out := runWF(t, root, "read", rel)
	if !strings.Contains(out, "narwhals") {
		t.Fatalf("read = %q", out)
	}
	hits := runWF(t, root, "search", "narwhals")
	if !strings.Contains(hits, rel) {
		t.Fatalf("search = %q", hits)
	}
	// A fresh process after an index rebuild still finds it.
	if _, err := os.Stat(filepath.Join(root, "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	runWF(t, root, "reindex")
	if hits := runWF(t, root, "search", "narwhals"); !strings.Contains(hits, rel) {
		t.Fatalf("search after reindex = %q", hits)
	}
	// The truth is a Markdown file, not the database.
	data, err := os.ReadFile(filepath.Join(root, "user", rel))
	if err != nil || !strings.Contains(string(data), "narwhals") {
		t.Fatalf("topic file: %v %q", err, data)
	}
}

// Review lists proposals and accepts one across processes.
func TestCrossProcessReview(t *testing.T) {
	root := t.TempDir()
	cfg := loadRoot(root)
	s, err := openAt(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Propose(context.Background(), proposal("accept me across processes"))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	if list := runWF(t, root, "review"); !strings.Contains(list, id) {
		t.Fatalf("review = %q, want %s", list, id)
	}
	if out := runWF(t, root, "review", "--accept", id); !strings.Contains(out, "accepted") {
		t.Fatalf("accept = %q", out)
	}
	if hits := runWF(t, root, "search", "accept"); !strings.Contains(hits, "topics/") {
		t.Fatalf("accepted entry not searchable: %q", hits)
	}
	if log := runWF(t, root, "log"); !strings.Contains(log, "add") {
		t.Fatalf("log = %q", log)
	}
}
