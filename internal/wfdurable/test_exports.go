package wfdurable

import "database/sql"

// TestPendingReqCount reports the reserved (not yet published) request IDs.
func (s *Session) TestPendingReqCount() int {
	s.view.RLock()
	defer s.view.RUnlock()
	return len(s.pending)
}

// TestMigrationStep describes one ordered migration step for external tests.
type TestMigrationStep struct {
	From, To int
	Name     string
	Apply    func(*sql.Tx) error
}

// TestApplyMigrationChain runs an ordered migration chain inside tx so tests
// can exercise version tracking, ordering and transactional rollback.
func TestApplyMigrationChain(tx *sql.Tx, from, to int, steps []TestMigrationStep) error {
	chain := make([]migration, len(steps))
	for i, s := range steps {
		chain[i] = migration{from: s.From, to: s.To, name: s.Name, apply: s.Apply}
	}
	return applyMigrationChain(tx, from, to, chain)
}
