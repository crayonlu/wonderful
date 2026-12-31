package wfdurable

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdb"
)

// Fork copies a flushed source session database to dstID. The destination must
// not already exist. After Fork, Open(dstID) reads the same entries as the
// source, and later writes to either session stay independent.
func (m *Manager) Fork(srcID, dstID string) error {
	srcPath, err := m.Path(srcID)
	if err != nil {
		return err
	}
	dstPath, err := m.Path(dstID)
	if err != nil {
		return err
	}
	if srcID == dstID {
		return &wfcore.WFError{Code: wfcore.WF7003, Op: "fork_same_id",
			Msg: "source and destination session ids must differ"}
	}
	if _, err := os.Stat(srcPath); err != nil {
		if os.IsNotExist(err) {
			return &wfcore.WFError{Code: wfcore.WF7003, Op: "fork_missing_source",
				Msg: fmt.Sprintf("source session %q does not exist", srcID)}
		}
		return err
	}
	if dstExists(dstPath) {
		return &wfcore.WFError{Code: wfcore.WF7003, Op: "fork_dst_exists",
			Msg: fmt.Sprintf("destination session %q already exists", dstID)}
	}

	src, opened, err := m.sessionForFork(srcID)
	if err != nil {
		return err
	}
	if opened {
		defer m.Detach(srcID)
	}
	if err := src.Flush(context.Background()); err != nil {
		return err
	}
	src.inflight.Wait()
	src.line.Lock()
	defer src.line.Unlock()
	if err := checkpointSession(src); err != nil {
		return err
	}
	if err := copySessionFiles(srcPath, dstPath); err != nil {
		_ = os.Remove(dstPath)
		_ = os.Remove(dstPath + "-wal")
		_ = os.Remove(dstPath + "-shm")
		return err
	}
	wfdb.Secure(dstPath)
	return nil
}

func (m *Manager) sessionForFork(srcID string) (*Session, bool, error) {
	m.mu.Lock()
	src := m.sessions[srcID]
	m.mu.Unlock()
	if src != nil {
		return src, false, nil
	}
	src, err := m.OpenDetached(srcID)
	if err != nil {
		return nil, false, err
	}
	return src, true, nil
}

func checkpointSession(s *Session) error {
	sqlite, ok := s.store.(*SQLiteStorage)
	if !ok {
		return nil
	}
	if _, err := sqlite.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return &wfcore.WFError{Code: wfcore.WF7002, Op: "fork_checkpoint", Msg: err.Error()}
	}
	return nil
}

func dstExists(path string) bool {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func copySessionFiles(srcPath, dstPath string) error {
	if err := copyFileExclusive(srcPath, dstPath); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		src := srcPath + suffix
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if err := copyFileExclusive(src, dstPath+suffix); err != nil {
			return err
		}
	}
	return nil
}

func copyFileExclusive(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return &wfcore.WFError{Code: wfcore.WF7003, Op: "fork_dst_exists",
				Msg: fmt.Sprintf("destination %q already exists", dst)}
		}
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
