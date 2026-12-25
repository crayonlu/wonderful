//go:build windows

package wfcredentials

// acquireFileLock is a no-op on Windows: writes still commit through an atomic
// rename, so a torn file is impossible, though two processes racing the same
// map can still lose one update.
func acquireFileLock(string) (func(), error) { return func() {}, nil }
