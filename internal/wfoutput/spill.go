package wfoutput

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

var tokenRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Service shapes tool output and serves recall requests.
type Service struct {
	cfg Config

	mu       sync.Mutex
	readers  map[string]int
	deleting map[string]bool

	startOnce sync.Once
	stopOnce  sync.Once
	stop      chan struct{}
	done      chan struct{}
}

// NewService builds a Service from config.
func NewService(cfg Config) *Service {
	return &Service{
		cfg: cfg, readers: map[string]int{}, deleting: map[string]bool{},
		stop: make(chan struct{}), done: make(chan struct{}),
	}
}

// Config returns the active configuration.
func (s *Service) Config() Config { return s.cfg }

// spill writes already-redacted content and returns its token and absolute path.
func (s *Service) spill(content string) (*SpillRef, error) {
	if err := os.MkdirAll(s.cfg.SpillDir, 0o700); err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF3902, Op: "spill_mkdir", Msg: err.Error()}
	}
	if err := os.Chmod(s.cfg.SpillDir, 0o700); err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF3902, Op: "spill_dir_mode", Msg: err.Error()}
	}
	data := []byte(content)
	for attempt := 0; attempt < 100; attempt++ {
		key := content
		if attempt > 0 {
			key = content + "\x00" + fmt.Sprint(attempt)
		}
		sum := sha256.Sum256([]byte(key))
		token := hex.EncodeToString(sum[:8])
		path := filepath.Join(s.cfg.SpillDir, token+".txt")
		existing, err := os.ReadFile(path)
		if err == nil && !errors.Is(err, os.ErrNotExist) {
			if string(existing) == content {
				_ = os.Chmod(path, 0o600)
				return s.ref(token, path, len(data))
			}
			continue
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, &wfcore.WFError{Code: wfcore.WF3902, Op: "spill_write", Msg: err.Error()}
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, &wfcore.WFError{Code: wfcore.WF3902, Op: "spill_chmod", Msg: err.Error()}
		}
		return s.ref(token, path, len(data))
	}
	return nil, &wfcore.WFError{Code: wfcore.WF3902, Op: "spill_token_collision",
		Msg: "could not allocate a unique spill token"}
}

func (s *Service) ref(token, path string, n int) (*SpillRef, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF3902, Op: "spill_abs", Msg: err.Error()}
	}
	return &SpillRef{Token: token, AbsPath: abs, Bytes: n}, nil
}

func (s *Service) readSpill(token string) ([]byte, error) {
	if !tokenRe.MatchString(token) {
		return nil, &wfcore.WFError{Code: wfcore.WF3901, Op: "unknown_token",
			Msg: fmt.Sprintf("invalid spill token %q", token)}
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.SpillDir, token+".txt"))
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF3901, Op: "unknown_token",
			Msg: fmt.Sprintf("no spill file for token %q", token)}
	}
	return b, nil
}

// acquire registers a reader. It returns false while the token is being
// deleted; the caller then treats the token as gone instead of racing unlink.
func (s *Service) acquire(token string) (func(), bool) {
	s.mu.Lock()
	if s.deleting[token] {
		s.mu.Unlock()
		return nil, false
	}
	s.readers[token]++
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if s.readers[token] <= 1 {
			delete(s.readers, token)
		} else {
			s.readers[token]--
		}
		s.mu.Unlock()
	}, true
}

// tryDelete reserves a token for removal only when no reader holds it.
func (s *Service) tryDelete(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readers[token] > 0 || s.deleting[token] {
		return false
	}
	s.deleting[token] = true
	return true
}

func (s *Service) finishDelete(token string) {
	s.mu.Lock()
	delete(s.deleting, token)
	s.mu.Unlock()
}

// StartCleanup launches one background cleanup pass; it never blocks a turn.
func (s *Service) StartCleanup() {
	s.startOnce.Do(func() {
		go func() {
			defer close(s.done)
			_ = s.Cleanup(context.Background())
		}()
	})
}

// Stop waits for the background cleanup to finish.
func (s *Service) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
	s.startOnce.Do(func() { close(s.done) })
	<-s.done
}

// Cleanup removes expired spill files and trims the directory to its budget.
func (s *Service) Cleanup(ctx context.Context) error {
	if s.cfg.RetentionDays == 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.stop:
		return nil
	default:
	}
	files := s.spillFiles()
	cutoff := time.Now().Add(-s.cfg.Retention())
	total := int64(0)
	for _, f := range files {
		if f.mod.Before(cutoff) && s.tryDelete(f.token) {
			err := os.Remove(f.path)
			s.finishDelete(f.token)
			if err == nil {
				continue
			}
		}
		total += f.size
	}
	if total <= s.cfg.SpillBudgetBytes {
		return nil
	}
	remaining := s.spillFiles()
	sort.Slice(remaining, func(i, j int) bool { return remaining[i].mod.Before(remaining[j].mod) })
	for _, f := range remaining {
		if total <= s.cfg.SpillBudgetBytes {
			break
		}
		if !s.tryDelete(f.token) {
			continue
		}
		err := os.Remove(f.path)
		s.finishDelete(f.token)
		if err == nil {
			total -= f.size
		}
	}
	return nil
}

type spillFile struct {
	path  string
	token string
	size  int64
	mod   time.Time
}

func (s *Service) spillFiles() []spillFile {
	entries, err := os.ReadDir(s.cfg.SpillDir)
	if err != nil {
		return nil
	}
	out := make([]spillFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		token := strings.TrimSuffix(e.Name(), ".txt")
		if !tokenRe.MatchString(token) {
			continue
		}
		out = append(out, spillFile{
			path: filepath.Join(s.cfg.SpillDir, e.Name()), token: token,
			size: info.Size(), mod: info.ModTime(),
		})
	}
	return out
}
