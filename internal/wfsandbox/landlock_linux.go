//go:build linux

package wfsandbox

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Landlock filesystem access flags (linux/landlock.h). The bits a ruleset may
// handle depend on the kernel ABI: a bit unknown to the running kernel makes
// landlock_create_ruleset fail with EINVAL, so the handled mask is derived
// from the ABI version.
const (
	llExecute    = uint64(unix.LANDLOCK_ACCESS_FS_EXECUTE)
	llWriteFile  = uint64(unix.LANDLOCK_ACCESS_FS_WRITE_FILE)
	llReadFile   = uint64(unix.LANDLOCK_ACCESS_FS_READ_FILE)
	llReadDir    = uint64(unix.LANDLOCK_ACCESS_FS_READ_DIR)
	llRemoveDir  = uint64(unix.LANDLOCK_ACCESS_FS_REMOVE_DIR)
	llRemoveFile = uint64(unix.LANDLOCK_ACCESS_FS_REMOVE_FILE)
	llMakeChar   = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_CHAR)
	llMakeDir    = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_DIR)
	llMakeReg    = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_REG)
	llMakeSock   = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_SOCK)
	llMakeFifo   = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_FIFO)
	llMakeBlock  = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK)
	llMakeSym    = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_SYM)
	llRefer      = uint64(unix.LANDLOCK_ACCESS_FS_REFER)
	llTruncate   = uint64(unix.LANDLOCK_ACCESS_FS_TRUNCATE)
	llIoctlDev   = uint64(unix.LANDLOCK_ACCESS_FS_IOCTL_DEV)
)

const (
	llReadRights = llExecute | llReadFile | llReadDir
	llBaseRights = llReadRights | llWriteFile | llRemoveDir | llRemoveFile |
		llMakeChar | llMakeDir | llMakeReg | llMakeSock | llMakeFifo | llMakeBlock | llMakeSym
)

// llRulesetAttr mirrors struct landlock_ruleset_attr. Only the ABI-1 field is
// passed (size 8), which every kernel with Landlock accepts.
type llRulesetAttr struct {
	HandledAccessFS uint64
}

// llPathBeneath mirrors the packed struct landlock_path_beneath_attr: the
// kernel copies its 12 bytes, which are the first 12 bytes of this struct.
type llPathBeneath struct {
	AllowedAccess uint64
	ParentFD      int32
}

// landlockABI returns the kernel's Landlock ABI version, or 0 when the kernel
// has no Landlock support (ENOSYS / EOPNOTSUPP).
func landlockABI() int {
	r, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0,
		unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0
	}
	return int(r)
}

// landlockFSMask returns every filesystem right the kernel ABI understands.
func landlockFSMask(abi int) uint64 {
	m := llBaseRights
	if abi >= 2 {
		m |= llRefer
	}
	if abi >= 3 {
		m |= llTruncate
	}
	if abi >= 5 {
		m |= llIoctlDev
	}
	return m
}

// applyLandlock restricts the calling thread (and everything it execs or
// forks) to reading everywhere and writing only the given roots plus the
// sandbox's fresh /dev and /tmp. Callers must keep the goroutine on one OS
// thread until exec: Landlock is a per-thread attribute, and a goroutine that
// migrated after restrict_self would exec unrestricted.
func applyLandlock(rwRoots []string) error {
	abi := landlockABI()
	if abi < 1 {
		return nil // no Landlock on this kernel; bwrap still confines
	}
	attr := llRulesetAttr{HandledAccessFS: landlockFSMask(abi)}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET,
		uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", errno)
	}
	ruleset := int(fd)
	defer unix.Close(ruleset)
	mask := attr.HandledAccessFS
	for _, p := range []string{"/", "/proc", "/sys", "/run"} {
		if err := llAddPath(ruleset, p, llReadRights&mask); err != nil {
			return err
		}
	}
	for _, p := range append([]string{"/dev", "/tmp"}, rwRoots...) {
		if err := llAddPath(ruleset, p, mask); err != nil {
			return err
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(NO_NEW_PRIVS): %w", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(ruleset), 0, 0); errno != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", errno)
	}
	return nil
}

// llAddPath adds one path-beneath rule. A path that does not exist in this
// sandbox's mount view is skipped: bwrap only exposes /proc, /sys and /run if
// the host has them.
func llAddPath(ruleset int, path string, access uint64) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT || err == unix.ENOTDIR {
			return nil
		}
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer unix.Close(fd)
	rule := llPathBeneath{AllowedAccess: access, ParentFD: int32(fd)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset),
		unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("landlock_add_rule(%s): %w", path, errno)
	}
	return nil
}
