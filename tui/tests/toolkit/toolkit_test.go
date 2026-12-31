package toolkit_test

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/view"
	"github.com/creack/pty"
)

func tuiRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestToolkitModuleUsesOfficialPaths(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(tuiRoot(t), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"charm.land/bubbletea/v2 v2.4.1",
		"charm.land/lipgloss/v2 v2.1.1",
		"charm.land/bubbles/v2 v2.2.2",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("tui/go.mod missing %s", want)
		}
	}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "require") && !strings.HasPrefix(line, "replace") && !strings.HasPrefix(line, "github.com/") && !strings.HasPrefix(line, "charm.land/") && !strings.HasPrefix(line, "golang.org/") {
			continue
		}
		for _, banned := range []string{
			"github.com/charmbracelet/bubbletea",
			"github.com/charmbracelet/glamour",
			"github.com/crayonlu/wonderful",
		} {
			if strings.Contains(line, banned) {
				t.Errorf("tui/go.mod dependency line contains forbidden path %s: %s", banned, line)
			}
		}
	}
}

var ansiCSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func ansiBalanced(s string) bool {
	return !strings.Contains(ansiCSI.ReplaceAllString(s, ""), "\x1b")
}

func TestTextUtilWidthAndTruncateCJK(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"中文测试", 8, "中文测试"},
		{"中文测试", 5, "中文…"},
		{"中文测试", 2, "…"},
		{"中文测试", 1, ""},
		{"\x1b[31m中文测试\x1b[0m", 5, "\x1b[31m中文…\x1b[0m"},
		{"hello", 3, "he…"},
	}
	for _, tc := range cases {
		got := textutil.Truncate(tc.in, tc.max)
		if got != tc.want {
			t.Errorf("Truncate(%q,%d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
		if w := textutil.Width(got); w > tc.max {
			t.Errorf("Width(%q) = %d > %d", got, w, tc.max)
		}
		if !ansiBalanced(got) {
			t.Errorf("unbalanced ANSI in %q", got)
		}
	}
	if w := textutil.Width("中文"); w != 4 {
		t.Fatalf("Width(中文) = %d, want 4", w)
	}
	if w := textutil.Width("中文\x1b[K"); w != 4 {
		t.Fatalf("Width(中文 + CSI K) = %d, want 4", w)
	}
}

func TestProptestTruncatePreservesANSIAndWidth(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	fragments := []string{
		"中", "文", "a", "🚀", "e\u0301", "\x1b[31m", "\x1b[0m",
		"\x1b[1;38;2;1;2;3m", "/", "very-long-path-segment",
	}
	for i := 0; i < 500; i++ {
		var b strings.Builder
		for j := 0; j < 1+rng.Intn(18); j++ {
			b.WriteString(fragments[rng.Intn(len(fragments))])
		}
		s := b.String()
		max := 1 + rng.Intn(200)
		got := textutil.Truncate(s, max)
		if w := textutil.Width(got); w > max {
			t.Fatalf("case %d: Width(%q)=%d > %d (input %q)", i, got, w, max, s)
		}
		if !ansiBalanced(got) {
			t.Fatalf("case %d: unbalanced ANSI in %q", i, got)
		}
	}
}

func fixtureState() view.ViewState {
	return view.ViewState{
		Title:      "wonderful / Dashboard — 中文会话",
		Lines:      []string{"  ● working  /Users/crayonlu/Code/wdf 实现 C/S 架构", "  ◐ needs_input 审批 fs.write /tmp/x", "  ○ idle 后台任务"},
		StatusLine: "3 sessions · 1 needs input",
		Mode:       "simple",
	}
}

func TestRenderLinesFitWidth(t *testing.T) {
	for _, width := range []int{1, 10, 40, 80, 120} {
		out := view.Render(fixtureState(), view.Size{Width: width, Height: 12}, theme.Terminal())
		for _, line := range strings.Split(out, "\n") {
			if w := textutil.Width(line); w > width {
				t.Errorf("width=%d line %q has visible width %d", width, line, w)
			}
		}
	}
}

func TestRenderGoldenAcrossSizes(t *testing.T) {
	dir := filepath.Join(tuiRoot(t), "tests", "testdata")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range []view.Size{{Width: 80, Height: 24}, {Width: 40, Height: 12}, {Width: 120, Height: 40}} {
		name := "render_" + itoa(sz.Width) + "x" + itoa(sz.Height) + ".golden"
		p := filepath.Join(dir, name)
		got := view.Render(fixtureState(), sz, theme.Terminal()) + "\n"
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", p, err)
		}
		if string(want) != got {
			t.Errorf("golden mismatch %s:\nwant %q\ngot  %q", name, string(want), got)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestRenderUsesOnlyThemeColors(t *testing.T) {
	dir := filepath.Join(tuiRoot(t), "view")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(`\x1b[`)) || bytes.Contains(b, []byte("\x1b[")) {
			t.Errorf("%s hardcodes ANSI colour escapes", e.Name())
		}
	}
	// Named ANSI-16 slots survive 256/16 quantization and clear under Mono.
	full := theme.Terminal()
	if full.Accent == "" {
		t.Fatal("terminal theme has no accent")
	}
	q256 := theme.Quantize(full, theme.ANSI256)
	q16 := theme.Quantize(full, theme.ANSI16)
	mono := theme.Quantize(full, theme.Mono)
	if q256.Accent == "" || q16.Accent == "" || mono.Accent != "" {
		t.Fatalf("quantization failed: 256=%q 16=%q mono=%q", q256.Accent, q16.Accent, mono.Accent)
	}
}

func TestTuiBinaryPtyStartupQuit(t *testing.T) {
	root := tuiRoot(t)
	bin := filepath.Join(t.TempDir(), "wf-tui")
	build := exec.Command("go", "build", "-o", bin, "./cmd/wf-tui")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build wf-tui: %v\n%s", err, out)
	}
	cmd := exec.Command(bin)
	// Clear inherited C/S env so the standalone PTY startup/quit test stays
	// hermetic even when a wf-server socket is exported in the environment.
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "WF_SERVER_SOCKET=", "WF_SERVER_TOKEN=")
	f, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out bytes.Buffer
	done := make(chan error, 1)
	readDone := make(chan struct{})
	go func() {
		_, _ = out.ReadFrom(f)
		close(readDone)
	}()
	go func() { done <- cmd.Wait() }()
	// Send q shortly after startup so the alternate screen is entered.
	time.Sleep(250 * time.Millisecond)
	if _, err := f.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("wf-tui exit: %v", err)
		}
	case <-time.After(4 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("wf-tui did not exit after q")
	}
	// Wait for the PTY reader to finish before inspecting the buffer.
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
	}
	s := out.String()
	if !strings.Contains(s, "\x1b[?1049h") {
		t.Errorf("alt-screen enter sequence not observed")
	}
	if !strings.Contains(s, "wonderful") {
		t.Errorf("initial view not rendered:\n%s", s)
	}
}
