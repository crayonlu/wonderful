package wfshell

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// ShapedOutput is what the model sees, plus the full spill path.
type ShapedOutput struct {
	Text       string
	Truncated  bool
	SpillPath  string
	TotalBytes int64
}

type collector struct {
	mu        sync.Mutex
	cfg       Config
	total     int64
	head      []byte
	tail      []byte
	buf       []byte // only while total <= MaxOutputBytes
	spill     *os.File
	spillPath string
	spillErr  error
	// progress receives each write chunk (outside the lock) so a long command
	// can stream to the frontend without waiting for the process to exit.
	progress func(string)
}

func newCollector(cfg Config) *collector { return &collector{cfg: cfg} }

// setProgress installs the chunk sink. It must be set before the process starts.
func (c *collector) setProgress(fn func(string)) {
	c.mu.Lock()
	c.progress = fn
	c.mu.Unlock()
}

func (c *collector) Write(p []byte) (int, error) {
	c.mu.Lock()
	c.total += int64(len(p))

	// head: first HeadBytes
	if len(c.head) < c.cfg.HeadBytes {
		n := c.cfg.HeadBytes - len(c.head)
		if n > len(p) {
			n = len(p)
		}
		c.head = append(c.head, p[:n]...)
	}
	// tail ring
	tailCap := c.cfg.MaxOutputBytes - c.cfg.HeadBytes
	if tailCap > 0 {
		c.tail = append(c.tail, p...)
		if len(c.tail) > tailCap {
			c.tail = c.tail[len(c.tail)-tailCap:]
		}
	}

	if c.total > int64(c.cfg.MaxOutputBytes) && c.spill == nil && c.spillErr == nil {
		if err := os.MkdirAll(c.cfg.SpillDir, 0o755); err != nil {
			c.spillErr = &wfcore.WFError{Code: wfcore.WF3306, Op: "spill_failed", Msg: err.Error()}
		} else if f, err := os.CreateTemp(c.cfg.SpillDir, "shell-*.log"); err != nil {
			c.spillErr = &wfcore.WFError{Code: wfcore.WF3306, Op: "spill_failed", Msg: err.Error()}
		} else {
			c.spill = f
			if abs, err := filepath.Abs(f.Name()); err == nil {
				c.spillPath = abs
			}
			if len(c.buf) > 0 {
				_, _ = c.spill.Write(c.buf)
			}
			c.buf = nil
		}
	}
	if c.spill != nil {
		_, _ = c.spill.Write(p)
	} else if c.total <= int64(c.cfg.MaxOutputBytes) {
		c.buf = append(c.buf, p...)
	}
	cb := c.progress
	c.mu.Unlock()
	// The sink runs outside the lock: it may block on a slow stream consumer.
	if cb != nil && len(p) > 0 {
		cb(string(p))
	}
	return len(p), nil
}

// Shape returns the model-visible output. Safe to call while the process runs.
func (c *collector) Shape() (ShapedOutput, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.spillErr != nil {
		return ShapedOutput{}, c.spillErr
	}
	if c.total <= int64(c.cfg.MaxOutputBytes) {
		return ShapedOutput{Text: strings.ToValidUTF8(string(c.buf), "\uFFFD"), TotalBytes: c.total}, nil
	}
	path := c.spillPath
	if c.spill != nil {
		_ = c.spill.Sync()
		if abs, err := filepath.Abs(c.spill.Name()); err == nil {
			path = abs
			c.spillPath = abs
		}
	}
	marker := fmt.Sprintf("\n... [truncated %d bytes; full output: %s] ...\n", c.total-int64(c.cfg.MaxOutputBytes), path)
	text := strings.ToValidUTF8(string(c.head)+marker+string(c.tail), "\uFFFD")
	return ShapedOutput{Text: text, Truncated: true, SpillPath: path, TotalBytes: c.total}, nil
}

func (c *collector) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.spill != nil {
		_ = c.spill.Close()
		c.spill = nil
	}
}
