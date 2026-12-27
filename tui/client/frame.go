package client

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxFrameBytes mirrors the wf.server.v1 frame limit (0803).
const MaxFrameBytes = 64 * 1024 * 1024

var (
	// ErrFrameTooLarge is returned for a frame above MaxFrameBytes.
	ErrFrameTooLarge = errors.New("wf.server.v1: frame exceeds 64 MiB")
	// ErrInvalidFrame is returned for a zero-length or malformed frame.
	ErrInvalidFrame = errors.New("wf.server.v1: invalid frame")
)

// writeFrame writes one 4-byte big-endian length-prefixed JSON frame.
func writeFrame(w io.Writer, payload []byte) error {
	if len(payload) == 0 || len(payload) > MaxFrameBytes {
		return ErrFrameTooLarge
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

// readFrame reads one 4-byte big-endian length-prefixed JSON frame.
func readFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return nil, fmt.Errorf("%w: empty frame", ErrInvalidFrame)
	}
	if n > MaxFrameBytes {
		return nil, ErrFrameTooLarge
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
