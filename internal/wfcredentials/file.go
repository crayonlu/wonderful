package wfcredentials

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type fileFormat struct {
	Refs map[string]string `toml:"refs"`
}

// FileStore is the 0600 / atomic-write CredentialStore strategy (issue 0505).
// File values win over the EnvStore fallback.
type FileStore struct {
	mu       sync.RWMutex
	path     string
	refs     map[wfcore.CredentialRef]string
	fallback *EnvStore
	warning  error
}

// OpenFileStore loads credentials.toml (missing file = empty store). It repairs
// a too-loose mode to 0600 and exposes the repair via LastWarning (WF6301).
func OpenFileStore(path string) (*FileStore, error) {
	s := &FileStore{path: path, fallback: NewEnvStore()}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *FileStore) load() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("credentials dir: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs = map[wfcore.CredentialRef]string{}
	s.warning = nil
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read credentials: %w", err)
	}
	if fi, err := os.Stat(s.path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(s.path, 0o600)
		s.warning = &wfcore.WFError{Code: wfcore.WF6301, Op: "credentials_mode_repaired",
			Msg: "credentials file was group/other readable; repaired to 0600", Hint: "keep the file at 0600"}
	}
	var raw fileFormat
	if err := toml.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("parse credentials: %w", err)
	}
	for k, v := range raw.Refs {
		s.refs[wfcore.CredentialRef(k)] = v
	}
	return nil
}

// LastWarning reports the last permission repair (WF6301), if any.
func (s *FileStore) LastWarning() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.warning
}

// Resolve returns the file value, then the env fallback.
func (s *FileStore) Resolve(ctx context.Context, ref wfcore.CredentialRef) (*wfcore.SecretHandle, error) {
	s.mu.RLock()
	v, ok := s.refs[ref]
	s.mu.RUnlock()
	if ok && v != "" {
		return wfcore.NewSecretHandle(ref, v), nil
	}
	return s.fallback.Resolve(ctx, ref)
}

// Refresh re-reads the file (sibling-process updates).
func (s *FileStore) Refresh(context.Context) error { return s.load() }

// Insert writes a credential atomically (temp + fsync + rename, 0600).
func (s *FileStore) Insert(_ context.Context, ref wfcore.CredentialRef, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs[ref] = secret
	return s.saveLocked()
}

// Remove deletes a credential atomically.
func (s *FileStore) Remove(_ context.Context, ref wfcore.CredentialRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.refs, ref)
	return s.saveLocked()
}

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
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	if err := tmp.Close(); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return &wfcore.WFError{Code: wfcore.WF6302, Op: "credentials_atomic_write", Msg: err.Error()}
	}
	return os.Chmod(s.path, 0o600)
}
