package wfoutput

// TestHoldToken marks a spill token as in use so cleanup tests can prove the
// cleanup pass skips a file being read. Production code never calls this.
func TestHoldToken(s *Service, token string) func() {
	release, ok := s.acquire(token)
	if !ok {
		return func() {}
	}
	return release
}
