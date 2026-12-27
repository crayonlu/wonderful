//go:build !darwin && !linux

package transport

import (
	"errors"
	"net"
)

func PeerUID(conn net.Conn) (uint32, error) {
	return 0, errors.New("peer uid unsupported on this platform")
}
