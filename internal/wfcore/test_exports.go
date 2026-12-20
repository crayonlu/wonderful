package wfcore

// ResetRegistryForTest clears the process-wide registry and re-seeds the real
// builtins. It exists only so external-package tests (the tests/ tree) can build
// isolated fixtures; production code never calls it.
func ResetRegistryForTest() { resetRegistryForTest() }
