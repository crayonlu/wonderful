package wfcredentials

import (
	"errors"
	"os"
)

// FailWriteForTest injects a failure into the atomic write path ("sync" or
// "rename"), or clears it with "none". External tests use it to prove the old
// 0600 file survives a failed commit.
func (s *FileStore) FailWriteForTest(stage string) {
	switch stage {
	case "sync":
		s.syncFn = func(*os.File) error { return errors.New("injected sync failure") }
	case "rename":
		s.renameFn = func(string, string) error { return errors.New("injected rename failure") }
	case "none":
		s.syncFn, s.renameFn = nil, nil
	}
}
