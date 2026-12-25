//go:build !windows

package wfcredentials

import (
	"os"
	"syscall"
)

// acquireFileLock takes the advisory lock that serialises credential writes
// between processes. The lock file is separate from the credentials file so a
// rename never invalidates the held descriptor.
func acquireFileLock(path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
