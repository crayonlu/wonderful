package wfcredentials

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type fileFormat struct {
	Refs map[string]string `toml:"refs"`
}

// Options configures a FileStore (0505).
type Options struct {
	Path        string
	Strict      bool
	EnvFallback bool
}

// FileStore is the 0600 / atomic-write CredentialStore strategy (issue 0505).
// File values win over the EnvStore fallback.
type FileStore struct {
	mu       sync.RWMutex
	path     string
	refs     map[wfcore.CredentialRef]string
	fallback *EnvStore
	useEnv   bool
	strict   bool
	warning  error

	// Observer receives one CredentialResolved per resolve (ref + presence
	// only). It is called without any lock held.
	Observer func(wfcore.CapabilityEvent)

	// cx reaches an optional redactor. The lookup is deferred to the first
	// resolve because plugin Init order is not fixed.
	cx       *wfcore.PluginCtx
	bindOnce sync.Once
	sink     func(value, origin string)

	// Write-path seams; nil means the stdlib call. They exist so tests can
	// inject sync/rename failures without a real full disk.
	syncFn   func(*os.File) error
	renameFn func(string, string) error
}

// OpenFileStore loads credentials.toml (missing file = empty store) with the
// non-strict defaults: a too-loose mode is repaired and reported through
// LastWarning (WF6301).
func OpenFileStore(path string) (*FileStore, error) {
	return OpenFileStoreWith(Options{Path: path, EnvFallback: true})
}

// OpenFileStoreWith is the configured constructor. With Strict a loose mode is
// repaired and returned as WF6301 so startup fails loudly; the next start sees a
// clean 0600 file.
func OpenFileStoreWith(opts Options) (*FileStore, error) {
	s := &FileStore{path: opts.Path, fallback: NewEnvStore(), useEnv: opts.EnvFallback, strict: opts.Strict}
	if err := s.load(); err != nil {
		return nil, err
	}
	if s.strict {
		s.mu.RLock()
		w := s.warning
		s.mu.RUnlock()
		if w != nil {
			return nil, w
		}
	}
	return s, nil
}

func (s *FileStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

// loadLocked re-reads the file; the caller must hold the write lock.
func (s *FileStore) loadLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("credentials dir: %w", err)
	}
	s.refs = map[wfcore.CredentialRef]string{}
	s.warning = nil
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read credentials: %w", err)
	}
	s.ensureModeLocked()
	var raw fileFormat
	if err := toml.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("parse credentials: %w", err)
	}
	for k, v := range raw.Refs {
		s.refs[wfcore.CredentialRef(k)] = v
	}
	return nil
}

// ensureModeLocked repairs a group/other-readable file to 0600 and records the
// repair. Callers must hold the write lock.
func (s *FileStore) ensureModeLocked() {
	fi, err := os.Stat(s.path)
	if err != nil || fi.Mode().Perm()&0o077 == 0 {
		return
	}
	_ = os.Chmod(s.path, 0o600)
	s.warning = &wfcore.WFError{Code: wfcore.WF6301, Op: "credentials_mode_repaired",
		Msg: "credentials file was group/other readable; repaired to 0600", Hint: "keep the file at 0600"}
}

// checkMode re-asserts the mode on the read path (0505 AC-01).
func (s *FileStore) checkMode() {
	fi, err := os.Stat(s.path)
	if err != nil || fi.Mode().Perm()&0o077 == 0 {
		return
	}
	s.mu.Lock()
	s.ensureModeLocked()
	s.mu.Unlock()
}

// LastWarning reports the last permission repair (WF6301), if any.
func (s *FileStore) LastWarning() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.warning
}

// Refs lists the stored reference names in sorted order. Values are never
// returned, so the list is safe to print.
func (s *FileStore) Refs() []wfcore.CredentialRef {
	s.mu.RLock()
	out := make([]wfcore.CredentialRef, 0, len(s.refs))
	for k := range s.refs {
		out = append(out, k)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Bind attaches the plugin ctx so the store can register resolved values with a
// redactor and answer Restore for its own origins.
func (s *FileStore) Bind(cx *wfcore.PluginCtx) { s.cx = cx }

// registerLocked makes the value known to the redactor. Only a non-secret origin
// label is shared; the value stays in this process.
func (s *FileStore) register(value, origin string) {
	s.bindOnce.Do(func() {
		if s.cx == nil {
			return
		}
		if reg, ok := wfcore.Get[wfcore.SecretRegistrar](s.cx); ok {
			s.sink = reg.RegisterSecret
		}
		if res, ok := wfcore.Get[wfcore.SecretOriginResolver](s.cx); ok {
			res.RegisterOriginResolver("credential:", s.lookup)
		}
	})
	if s.sink != nil {
		s.sink(value, origin)
	}
}

// lookup answers a Restore for "credential:<ref>" without touching the observer.
func (s *FileStore) lookup(ref string) (string, bool) {
	s.mu.RLock()
	v, ok := s.refs[wfcore.CredentialRef(ref)]
	useEnv := s.useEnv
	s.mu.RUnlock()
	if ok && v != "" {
		return v, true
	}
	if useEnv {
		if h, err := s.fallback.Resolve(context.Background(), wfcore.CredentialRef(ref)); err == nil {
			return h.Reveal(), true
		}
	}
	return "", false
}

// Resolve returns the file value, then the env fallback. The file mode is
// re-checked first, so an external chmod is repaired before the value leaves.
func (s *FileStore) Resolve(ctx context.Context, ref wfcore.CredentialRef) (*wfcore.SecretHandle, error) {
	s.checkMode()
	s.mu.RLock()
	v, ok := s.refs[ref]
	useEnv := s.useEnv
	s.mu.RUnlock()
	if ok && v != "" {
		s.register(v, "credential:"+string(ref))
		s.observe(ref, true)
		return wfcore.NewSecretHandle(ref, v), nil
	}
	if !useEnv {
		s.observe(ref, false)
		return nil, &wfcore.WFError{Code: wfcore.WF6300, Op: "credential_not_found",
			Msg:  "credential ref " + string(ref) + " is not set",
			Hint: "insert it with `wf credentials add " + string(ref) + "`"}
	}
	h, err := s.fallback.Resolve(ctx, ref)
	s.observe(ref, err == nil)
	return h, err
}

func (s *FileStore) observe(ref wfcore.CredentialRef, present bool) {
	if s.Observer != nil {
		s.Observer(wfcore.CredentialResolved{Ref: ref, Present: present})
	}
}

// Refresh re-reads the file (sibling-process updates).
func (s *FileStore) Refresh(context.Context) error { return s.load() }

// Insert writes a credential atomically (temp + fsync + rename, 0600). On a
// failure the in-memory map and the on-disk file keep their previous state.
func (s *FileStore) Insert(_ context.Context, ref wfcore.CredentialRef, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := acquireFileLock(s.path)
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_lock", Msg: err.Error()}
	}
	defer release()
	// Merge sibling-process writes under the lock so a concurrent add is never
	// overwritten by this process's stale snapshot.
	if err := s.loadLocked(); err != nil {
		return err
	}
	prev, had := s.refs[ref]
	s.refs[ref] = secret
	if err := s.saveLocked(); err != nil {
		if had {
			s.refs[ref] = prev
		} else {
			delete(s.refs, ref)
		}
		return err
	}
	return nil
}

// Remove deletes a credential atomically.
func (s *FileStore) Remove(_ context.Context, ref wfcore.CredentialRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := acquireFileLock(s.path)
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_lock", Msg: err.Error()}
	}
	defer release()
	if err := s.loadLocked(); err != nil {
		return err
	}
	prev, had := s.refs[ref]
	delete(s.refs, ref)
	if err := s.saveLocked(); err != nil {
		if had {
			s.refs[ref] = prev
		}
		return err
	}
	return nil
}

func (s *FileStore) sync(f *os.File) error {
	if s.syncFn != nil {
		return s.syncFn(f)
	}
	return f.Sync()
}

func (s *FileStore) rename(from, to string) error {
	if s.renameFn != nil {
		return s.renameFn(from, to)
	}
	return os.Rename(from, to)
}

// saveLocked writes the whole map through a temp file. The rename is the commit
// point, so a failure at any stage leaves the old 0600 file untouched.
func (s *FileStore) saveLocked() error {
	raw := fileFormat{Refs: map[string]string{}}
	for k, v := range s.refs {
		raw.Refs[string(k)] = v
	}
	b, err := toml.Marshal(raw)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".credentials-*")
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	if err := s.sync(tmp); err != nil {
		_ = tmp.Close()
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	if err := tmp.Close(); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	if err := s.rename(tmpName, s.path); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	return nil
}
