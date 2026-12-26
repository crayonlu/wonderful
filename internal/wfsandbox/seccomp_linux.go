//go:build linux

package wfsandbox

import (
	"encoding/binary"
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Per-host network enforcement for the Linux backend (BF-0502-NET-PERHOST).
//
// bwrap can only switch the network namespace on or off, and Landlock's
// network rules filter by port, not by host. A seccomp user-notification
// filter is the one unprivileged mechanism that can inspect the destination
// of connect(2)/sendto(2)/sendmsg(2): the supervisor process reads the
// sockaddr from the tracee and answers CONTINUE for an allowlisted ip:port or
// EPERM otherwise. The filter also rejects io_uring_setup so the connection
// cannot be issued through a ring the filter never sees, and kills any
// non-native-architecture syscall (32-bit compat) whose numbers would not
// match the filter.

const (
	bpfLDABS = 0x20 // BPF_LD | BPF_W | BPF_ABS
	bpfJEQ   = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	bpfRET   = 0x06 // BPF_RET | BPF_K

	seccompIoctlNotifRecv = 0xc0502100 // SECCOMP_IOCTL_NOTIF_RECV (sizeof seccomp_notif = 80)
	seccompIoctlNotifSend = 0xc0182101 // SECCOMP_IOCTL_NOTIF_SEND (sizeof seccomp_notif_resp = 24)

	seccompUserNotifContinue = 0x1 // SECCOMP_USER_NOTIF_FLAG_CONTINUE

	// seccomp_data field offsets.
	seccompOffNr   = 0
	seccompOffArch = 4
)

// seccompData mirrors struct seccomp_data.
type seccompData struct {
	Nr                 int32
	Arch               uint32
	InstructionPointer uint64
	Args               [6]uint64
}

// seccompNotif mirrors struct seccomp_notif (80 bytes).
type seccompNotif struct {
	ID    uint64
	PID   uint32
	Flags uint32
	Data  seccompData
}

// seccompNotifResp mirrors struct seccomp_notif_resp (24 bytes).
type seccompNotifResp struct {
	ID    uint64
	Val   int64
	Error int32
	Flags uint32
}

// seccompArch returns the AUDIT_ARCH_* constant of the running architecture.
func seccompArch() (uint32, bool) {
	switch runtime.GOARCH {
	case "amd64":
		return unix.AUDIT_ARCH_X86_64, true
	case "arm64":
		return unix.AUDIT_ARCH_AARCH64, true
	}
	return 0, false
}

// seccompUserNotifAvailable asks the kernel whether SECCOMP_RET_USER_NOTIF is
// implemented, without installing a filter (SECCOMP_GET_ACTION_AVAIL).
func seccompUserNotifAvailable() bool {
	action := uint32(unix.SECCOMP_RET_USER_NOTIF)
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_GET_ACTION_AVAIL, 0,
		uintptr(unsafe.Pointer(&action)))
	return errno == 0
}

// installSeccompListener installs the filter on the calling thread and returns
// the listener fd. The caller must be locked to its OS thread and exec
// afterwards so the filter (and only this thread) survives into the command.
func installSeccompListener() (int, error) {
	arch, ok := seccompArch()
	if !ok {
		return -1, fmt.Errorf("seccomp net filter: unsupported architecture %s", runtime.GOARCH)
	}
	filter := []unix.SockFilter{
		{Code: bpfLDABS, K: seccompOffArch},
		{Code: bpfJEQ, Jt: 1, Jf: 0, K: arch},
		{Code: bpfRET, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: bpfLDABS, K: seccompOffNr},
		{Code: bpfJEQ, Jt: 0, Jf: 1, K: uint32(unix.SYS_CONNECT)},
		{Code: bpfRET, K: unix.SECCOMP_RET_USER_NOTIF},
		{Code: bpfJEQ, Jt: 0, Jf: 1, K: uint32(unix.SYS_SENDTO)},
		{Code: bpfRET, K: unix.SECCOMP_RET_USER_NOTIF},
		{Code: bpfJEQ, Jt: 0, Jf: 1, K: uint32(unix.SYS_SENDMSG)},
		{Code: bpfRET, K: unix.SECCOMP_RET_USER_NOTIF},
		{Code: bpfJEQ, Jt: 0, Jf: 1, K: uint32(unix.SYS_IO_URING_SETUP)},
		{Code: bpfRET, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: bpfRET, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return -1, fmt.Errorf("prctl(NO_NEW_PRIVS): %w", err)
	}
	r, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER,
		unix.SECCOMP_FILTER_FLAG_NEW_LISTENER, uintptr(unsafe.Pointer(&prog)))
	if errno != 0 {
		return -1, fmt.Errorf("seccomp(NEW_LISTENER): %w", errno)
	}
	return int(r), nil
}

// resolveNetAllow turns host:port entries into the ip:port set the supervisor
// compares destinations against. Unresolvable entries allow nothing.
func resolveNetAllow(entries []string) map[string]struct{} {
	set := map[string]struct{}{}
	for _, entry := range entries {
		host, port, ok := strings.Cut(entry, ":")
		if !ok || host == "" || port == "" {
			continue
		}
		ips, err := net.LookupIP(host)
		if err != nil {
			continue
		}
		for _, ip := range ips {
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			set[net.JoinHostPort(ip.String(), port)] = struct{}{}
		}
	}
	return set
}

// superviseLoop answers seccomp notifications on listener until the fd stops
// delivering them (the supervised process tree exited).
func superviseLoop(listener int, allowed map[string]struct{}) {
	for {
		req := seccompNotif{}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(listener),
			uintptr(seccompIoctlNotifRecv), uintptr(unsafe.Pointer(&req)))
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return
		}
		resp := seccompNotifResp{ID: req.ID}
		if notificationAllowed(&req, allowed) {
			resp.Flags = seccompUserNotifContinue
		} else {
			resp.Error = -int32(unix.EPERM)
		}
		_, _, _ = unix.Syscall(unix.SYS_IOCTL, uintptr(listener),
			uintptr(seccompIoctlNotifSend), uintptr(unsafe.Pointer(&resp)))
	}
}

// notificationAllowed decides one intercepted syscall from the tracee's
// arguments and memory.
func notificationAllowed(n *seccompNotif, allowed map[string]struct{}) bool {
	pid := int(n.PID)
	switch int32(n.Data.Nr) {
	case unix.SYS_CONNECT:
		// connect(fd, addr, addrlen)
		return sockaddrAllowed(pid, n.Data.Args[1], int(n.Data.Args[2]), allowed)
	case unix.SYS_SENDTO:
		// sendto(fd, buf, len, flags, dest_addr, addrlen)
		if n.Data.Args[4] == 0 {
			return true // connected socket: connect() already checked the peer
		}
		return sockaddrAllowed(pid, n.Data.Args[4], int(n.Data.Args[5]), allowed)
	case unix.SYS_SENDMSG:
		// sendmsg(fd, msg, flags); struct msghdr starts with msg_name/msg_namelen
		var hdr [16]byte
		if err := readTracee(pid, n.Data.Args[1], hdr[:]); err != nil {
			return false
		}
		name := binary.LittleEndian.Uint64(hdr[0:8])
		namelen := int(binary.LittleEndian.Uint32(hdr[8:12]))
		if name == 0 {
			return true
		}
		return sockaddrAllowed(pid, name, namelen, allowed)
	}
	return false
}

// sockaddrAllowed reads a sockaddr from the tracee and checks it against the
// allowlist. Local families (UNIX, NETLINK, UNSPEC) are not network egress.
func sockaddrAllowed(pid int, addr uint64, addrlen int, allowed map[string]struct{}) bool {
	if addr == 0 || addrlen < 2 {
		return true
	}
	if addrlen > 128 {
		addrlen = 128
	}
	buf := make([]byte, addrlen)
	if err := readTracee(pid, addr, buf); err != nil {
		return false
	}
	family := binary.LittleEndian.Uint16(buf[0:2])
	switch family {
	case unix.AF_UNSPEC, unix.AF_UNIX, unix.AF_NETLINK:
		return true
	case unix.AF_INET:
		if addrlen < 8 {
			return false
		}
		return ipPortAllowed(net.IP(buf[4:8]), int(binary.BigEndian.Uint16(buf[2:4])), allowed)
	case unix.AF_INET6:
		if addrlen < 24 {
			return false
		}
		ip := net.IP(buf[8:24])
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		return ipPortAllowed(ip, int(binary.BigEndian.Uint16(buf[2:4])), allowed)
	default:
		return false
	}
}

func ipPortAllowed(ip net.IP, port int, allowed map[string]struct{}) bool {
	_, ok := allowed[net.JoinHostPort(ip.String(), strconv.Itoa(port))]
	return ok
}

// readTracee copies len(buf) bytes from the tracee at addr (process_vm_readv;
// the supervisor is an ancestor of the tracee, so Yama permits it).
func readTracee(pid int, addr uint64, buf []byte) error {
	if len(buf) == 0 {
		return nil
	}
	local := []unix.Iovec{{Base: &buf[0], Len: uint64(len(buf))}}
	remote := []unix.RemoteIovec{{Base: uintptr(addr), Len: len(buf)}}
	n, err := unix.ProcessVMReadv(pid, local, remote, 0)
	if err != nil {
		return err
	}
	if n != len(buf) {
		return fmt.Errorf("short read: %d of %d bytes", n, len(buf))
	}
	return nil
}
