package wfdurable

// TestPendingReqCount reports the reserved (not yet published) request IDs.
func (s *Session) TestPendingReqCount() int {
	s.view.RLock()
	defer s.view.RUnlock()
	return len(s.pending)
}
