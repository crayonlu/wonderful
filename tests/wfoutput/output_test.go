package wfoutput_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfoutput"
	"github.com/crayonlu/wonderful/internal/wftool"
)

func service(t *testing.T, mutate func(*wfoutput.Config)) (*wfoutput.Service, wfoutput.Config) {
	t.Helper()
	cfg := wfoutput.DefaultConfig()
	cfg.SpillDir = t.TempDir()
	cfg.DenoiseMinBytes = 64
	if mutate != nil {
		mutate(&cfg)
	}
	return wfoutput.NewService(cfg), cfg
}

func padded(s string) string { return s + strings.Repeat("padding line\n", 80) }

func TestDenoiseANSIAndProgress(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) { c.MaxInlineBytes = 8192 })
	out := svc.Shape(context.Background(), "shell", padded("\x1b[31mred\x1b[0m text\n10%\r50%\r100%\n"))
	if strings.Contains(out.ModelText, "\x1b") {
		t.Fatalf("ANSI escape kept: %q", out.ModelText)
	}
	if !strings.Contains(out.ModelText, "red text") {
		t.Fatalf("text lost: %q", out.ModelText)
	}
	if !strings.Contains(out.ModelText, "100%") || strings.Contains(out.ModelText, "10%") {
		t.Fatalf("progress not collapsed: %q", out.ModelText)
	}
	if cfg.MaxInlineBytes < len(out.ModelText) {
		t.Fatalf("model text over budget")
	}
}

func TestDenoiseDuplicates(t *testing.T) {
	svc, _ := service(t, func(c *wfoutput.Config) { c.MaxInlineBytes = 8192 })
	out := svc.Shape(context.Background(), "shell", padded("same\nsame\nsame\nsame\n"))
	if !strings.Contains(out.ModelText, "same ×4") {
		t.Fatalf("duplicates not collapsed: %q", out.ModelText)
	}
}

func TestDenoiseSkipsSmallOutput(t *testing.T) {
	svc, _ := service(t, nil)
	raw := "\x1b[31mred\x1b[0m\n"
	out := svc.Shape(context.Background(), "shell", raw)
	if out.ModelText != raw {
		t.Fatalf("small output rewritten: %q", out.ModelText)
	}
}

func TestShapeSpillsAndKeepsHeadTail(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 1024
		c.HeadBytes = 256
		c.MaxInlineLines = 100
	})
	var b strings.Builder
	b.WriteString("HEAD-MARKER\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&b, "middle-%03d-%s\n", i, strings.Repeat("x", 20))
	}
	b.WriteString("TAIL-MARKER\n")
	text := b.String()

	out := svc.Shape(context.Background(), "shell", text)
	if len(out.ModelText) > cfg.MaxInlineBytes {
		t.Fatalf("model text %d > budget %d", len(out.ModelText), cfg.MaxInlineBytes)
	}
	if out.Spill == nil {
		t.Fatal("expected spill")
	}
	if len(out.Spill.Token) != 16 || !filepath.IsAbs(out.Spill.AbsPath) {
		t.Fatalf("spill ref = %+v", out.Spill)
	}
	if !strings.Contains(out.ModelText, "HEAD-MARKER") || !strings.Contains(out.ModelText, "TAIL-MARKER") {
		t.Fatalf("head/tail missing:\n%s", out.ModelText)
	}
	if !strings.Contains(out.ModelText, out.Spill.Token) || !strings.Contains(out.ModelText, out.Spill.AbsPath) {
		t.Fatalf("recall hint missing:\n%s", out.ModelText)
	}
	if strings.Contains(out.ModelText, "middle-200") {
		t.Fatalf("middle not omitted:\n%s", out.ModelText)
	}

	data, err := os.ReadFile(out.Spill.AbsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != text {
		t.Fatalf("spill content differs from redacted original")
	}
	info, err := os.Stat(out.Spill.AbsPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("spill mode = %o, want 600", info.Mode().Perm())
	}
	if dirInfo, err := os.Stat(cfg.SpillDir); err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("spill dir mode = %v err=%v", dirInfo.Mode().Perm(), err)
	}
}

func TestShapeLineLimit(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 4096
		c.MaxInlineLines = 10
		c.HeadBytes = 1024
	})
	var b strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	out := svc.Shape(context.Background(), "grep", b.String())
	if out.Spill == nil {
		t.Fatal("expected spill for line limit")
	}
	if !strings.Contains(out.ModelText, "lines omitted") {
		t.Fatalf("line marker missing: %q", out.ModelText)
	}
	if lineCount(out.ModelText) > cfg.MaxInlineLines+3 {
		t.Fatalf("too many lines kept: %d", lineCount(out.ModelText))
	}
	if len(out.ModelText) > cfg.MaxInlineBytes {
		t.Fatalf("over byte budget")
	}
}

func uniqueLines(prefix string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%s %d\n", prefix, i)
	}
	return b.String()
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func TestShapeUTF8Boundary(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 100
		c.HeadBytes = 30
	})
	out := svc.Shape(context.Background(), "shell", strings.Repeat("世界", 100))
	if len(out.ModelText) > cfg.MaxInlineBytes {
		t.Fatalf("over budget")
	}
	if !utf8.ValidString(out.ModelText) {
		t.Fatal("shaped text is not valid UTF-8")
	}
}

func TestSpillFailureDegrades(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := wfoutput.DefaultConfig()
	cfg.SpillDir = blocker
	cfg.MaxInlineBytes = 512
	cfg.HeadBytes = 128
	svc := wfoutput.NewService(cfg)
	var b strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&b, "data line %d\n", i)
	}
	out := svc.Shape(context.Background(), "shell", b.String())
	if out.Spill != nil {
		t.Fatal("unexpected spill")
	}
	if !strings.Contains(out.ModelText, "spill failed") {
		t.Fatalf("degradation hint missing: %q", out.ModelText)
	}
	if len(out.ModelText) > cfg.MaxInlineBytes {
		t.Fatalf("over budget")
	}
}

func TestRecallOffsetLimitAndGrep(t *testing.T) {
	svc, _ := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 512
		c.HeadBytes = 128
	})
	text := "alpha\nneedle one\nbeta\nneedle two\nomega\n" + uniqueLines("filler", 200)
	out := svc.Shape(context.Background(), "shell", text)
	if out.Spill == nil {
		t.Fatal("expected spill")
	}
	chunk, err := svc.Recall(context.Background(), wfoutput.RecallReq{Token: out.Spill.Token, Offset: 0, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if chunk != "alpha\nneed" {
		t.Fatalf("chunk = %q", chunk)
	}
	pattern := "needle"
	filtered, err := svc.Recall(context.Background(), wfoutput.RecallReq{Token: out.Spill.Token, Grep: &pattern})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filtered, "needle one") || !strings.Contains(filtered, "needle two") || strings.Contains(filtered, "alpha") {
		t.Fatalf("grep result = %q", filtered)
	}
}

func TestRecallErrors(t *testing.T) {
	svc, _ := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 128
		c.HeadBytes = 32
	})
	cases := []struct {
		name string
		req  wfoutput.RecallReq
		want wfcore.WFCode
	}{
		{"unknown", wfoutput.RecallReq{Token: "0123456789abcdef"}, wfcore.WF3901},
		{"traversal", wfoutput.RecallReq{Token: "../../etc/passwd"}, wfcore.WF3901},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Recall(context.Background(), tc.req)
			if wfcore.CodeOf(err) != tc.want {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	text := uniqueLines("line", 100)
	out := svc.Shape(context.Background(), "shell", text)
	if _, err := svc.Recall(context.Background(), wfoutput.RecallReq{Token: out.Spill.Token, Offset: 1 << 20}); wfcore.CodeOf(err) != wfcore.WF3903 {
		t.Fatalf("offset err = %v", err)
	}
	bad := "["
	if _, err := svc.Recall(context.Background(), wfoutput.RecallReq{Token: out.Spill.Token, Grep: &bad}); wfcore.CodeOf(err) != wfcore.WF3904 {
		t.Fatalf("grep err = %v", err)
	}
}

func TestRecallResultReshaped(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 200
		c.HeadBytes = 60
	})
	out := svc.Shape(context.Background(), "shell", uniqueLines("payload line", 500))
	if out.Spill == nil {
		t.Fatal("expected spill")
	}
	recalled, err := svc.Recall(context.Background(), wfoutput.RecallReq{Token: out.Spill.Token, Limit: cfg.RecallMaxLimit})
	if err != nil {
		t.Fatal(err)
	}
	if len(recalled) > cfg.MaxInlineBytes {
		t.Fatalf("recall result %d > %d", len(recalled), cfg.MaxInlineBytes)
	}
	if !strings.Contains(recalled, "recall with token") {
		t.Fatalf("recall result not reshaped: %q", recalled)
	}
}

func TestCleanupExpiredFreshAndHeld(t *testing.T) {
	svc, cfg := service(t, nil)
	if err := os.MkdirAll(cfg.SpillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(token string, age time.Duration) string {
		path := filepath.Join(cfg.SpillDir, token+".txt")
		if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
		mod := time.Now().Add(-age)
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old := write("aaaaaaaaaaaaaaaa", 10*24*time.Hour)
	fresh := write("bbbbbbbbbbbbbbbb", time.Hour)
	held := write("cccccccccccccccc", 10*24*time.Hour)
	release := wfoutput.TestHoldToken(svc, "cccccccccccccccc")
	defer release()

	if err := svc.Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("expired file should be removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh file should stay")
	}
	if _, err := os.Stat(held); err != nil {
		t.Fatal("held file should stay")
	}
}

func TestCleanupBudget(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) {
		c.SpillBudgetBytes = 150
	})
	if err := os.MkdirAll(cfg.SpillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, token := range []string{"1111111111111111", "2222222222222222", "3333333333333333"} {
		path := filepath.Join(cfg.SpillDir, token+".txt")
		if err := os.WriteFile(path, make([]byte, 100), 0o600); err != nil {
			t.Fatal(err)
		}
		mod := time.Now().Add(-time.Duration(i+1) * time.Hour)
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(cfg.SpillDir)
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, e := range entries {
		info, _ := e.Info()
		total += info.Size()
	}
	if total > cfg.SpillBudgetBytes {
		t.Fatalf("total %d > budget %d", total, cfg.SpillBudgetBytes)
	}
}

func TestCleanupDisabled(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) { c.RetentionDays = 0 })
	if err := os.MkdirAll(cfg.SpillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.SpillDir, "dddddddddddddddd.txt")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	mod := time.Now().Add(-30 * 24 * time.Hour)
	_ = os.Chtimes(path, mod, mod)
	if err := svc.Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("cleanup disabled but file removed")
	}
}

func TestProptestShapedWithinBudgetValidUTF8(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 512
		c.HeadBytes = 128
		c.MaxInlineLines = 50
	})
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 100; i++ {
		buf := make([]byte, rng.Intn(20000))
		rng.Read(buf)
		out := svc.Shape(context.Background(), "tool", string(buf))
		if len(out.ModelText) > cfg.MaxInlineBytes {
			t.Fatalf("iteration %d: %d bytes over budget %d", i, len(out.ModelText), cfg.MaxInlineBytes)
		}
		if !utf8.ValidString(out.ModelText) {
			t.Fatalf("iteration %d: invalid UTF-8", i)
		}
	}
}

type bigTool struct{ text string }

func (bigTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object","properties":{}}`) }
func (bigTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (bigTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (bigTool) IsReadOnly() bool                          { return true }
func (bigTool) RequiresUserInteraction() bool             { return false }
func (b bigTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Content: b.text}, nil
}

func TestRegistryShapeAfterRedaction(t *testing.T) {
	svc, cfg := service(t, func(c *wfoutput.Config) {
		c.MaxInlineBytes = 512
		c.HeadBytes = 128
	})
	reg := wftool.New(wftool.Options{
		Redact: func(s string) string { return strings.ReplaceAll(s, "secret", "[redacted]") },
		Shape:  svc.ShapeResult,
	})
	if err := reg.Register("big", bigTool{text: "secret\n" + uniqueLines("body", 500)}); err != nil {
		t.Fatal(err)
	}
	res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "big", Args: json.RawMessage(`{}`), Index: 0}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res[0].Content) > cfg.MaxInlineBytes {
		t.Fatalf("result %d over budget", len(res[0].Content))
	}
	if !strings.Contains(res[0].Content, "recall with token") {
		t.Fatalf("not shaped: %q", res[0].Content)
	}
	var path string
	for _, line := range strings.Split(res[0].Content, "\n") {
		if i := strings.Index(line, "full output: "); i >= 0 {
			path = strings.TrimSuffix(line[i+len("full output: "):], "]")
		}
	}
	if path == "" {
		t.Fatalf("no spill path in %q", res[0].Content)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret") || !strings.Contains(string(data), "[redacted]") {
		t.Fatalf("spill was not redacted: %q", string(data))
	}
}

func TestConfigLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	body := fmt.Sprintf(`[plugins.options.tool.output]
max_inline_bytes = 4096
head_bytes = 1024
max_inline_lines = 100
spill_dir = %q
retention_days = 3
recall_default_limit = 1024
recall_max_limit = 4096
`, filepath.Join(dir, "spill"))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := wfoutput.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxInlineBytes != 4096 || cfg.HeadBytes != 1024 || cfg.RetentionDays != 3 {
		t.Fatalf("cfg = %+v", cfg)
	}
	if cfg.SpillDir != filepath.Join(dir, "spill") {
		t.Fatalf("spill dir = %q", cfg.SpillDir)
	}
}
