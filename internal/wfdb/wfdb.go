// Package wfdb holds small helpers for local SQLite files that persist user
// conversations, prompts, or text derived from them.
package wfdb

import (
	"os"
	"strings"
)

// Secure tightens a SQLite file (and any existing WAL/SHM sidecars) to 0600.
// It is called before sql.Open so a freshly created database — and the WAL and
// SHM files SQLite derives from its mode — are private from creation, and
// again after WAL pragmas so sidecars created later are also 0600. Existing
// 0644 databases are tightened in place and never truncated.
func Secure(dsn string) string {
	p := strings.TrimPrefix(dsn, "file:")
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if p == "" || p == ":memory:" {
		return p
	}
	// Use O_EXCL-free create without truncating an existing database.
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Close()
	}
	_ = os.Chmod(p, 0o600)
	SecureSidecars(p)
	return p
}

// SecureSidecars chmods -wal and -shm to 0600 when present.
func SecureSidecars(p string) {
	for _, ext := range []string{"-wal", "-shm"} {
		if info, err := os.Stat(p + ext); err == nil && !info.IsDir() {
			_ = os.Chmod(p+ext, 0o600)
		}
	}
}
