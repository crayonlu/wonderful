//go:build darwin

package transport

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// PeerUID returns the effective UID of the peer process on a Unix socket.
func PeerUID(conn net.Conn) (uint32, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix socket connection")
	}
	var uid uint32
	cred, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	cerr := error(nil)
	err = cred.Control(func(fd uintptr) {
		x, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if e != nil {
			cerr = e
			return
		}
		uid = uint32(x.Uid)
	})
	if err != nil {
		return 0, err
	}
	return uid, cerr
}
