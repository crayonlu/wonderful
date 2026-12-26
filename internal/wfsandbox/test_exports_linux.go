//go:build linux

package wfsandbox

// TestHookLandlockABI exposes the kernel's Landlock ABI version to tests.
func TestHookLandlockABI() int { return landlockABI() }

// TestHookSeccompNotifAvailable exposes the kernel's seccomp user-notification
// support to tests.
func TestHookSeccompNotifAvailable() bool { return seccompUserNotifAvailable() }
