// Package wire implements internal Dot V1 framing. Session ordering, control
// schemas and authorization are separate from this byte-level codec.
package wire

import (
	"encoding/binary"
	"errors"
	"github.com/yintaitech/dot/internal/e4metrics"
	"io"
)

const MaxPayload = 65536

type Type byte

const (
	Hello Type = iota + 1
	HelloAck
	Control
	Bytes
	End
	Error
)

var ErrInvalidFrame = errors.New("invalid V1 frame")

type Frame struct {
	Type    Type
	Payload []byte
}

func valid(t Type, n uint32) bool {
	return t >= Hello && t <= Error && n > 0 && n <= MaxPayload
}

// ReadFrame reads exactly one frame. A clean EOF is not protocol success;
// the session layer must require a verified END and no trailing data.
func ReadFrame(r io.Reader) (Frame, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return Frame{}, err
	}
	n, t := binary.BigEndian.Uint32(h[:4]), Type(h[4])
	if !valid(t, n) {
		return Frame{}, ErrInvalidFrame
	}
	p := make([]byte, int(n))
	if _, err := io.ReadFull(r, p); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return Frame{}, err
	}
	e4metrics.Frame("read", byte(t), len(p))
	return Frame{Type: t, Payload: p}, nil
}

// WriteFrame validates the entire frame before writing any bytes. On a write
// error the session must close; never retry a partially sent accepting frame.
func WriteFrame(w io.Writer, f Frame) error {
	if len(f.Payload) > MaxPayload || !valid(f.Type, uint32(len(f.Payload))) {
		return ErrInvalidFrame
	}
	var h [5]byte
	binary.BigEndian.PutUint32(h[:4], uint32(len(f.Payload)))
	h[4] = byte(f.Type)
	if err := writeExact(w, h[:]); err != nil {
		return err
	}
	if err := writeExact(w, f.Payload); err != nil {
		return err
	}
	e4metrics.Frame("write", byte(f.Type), len(f.Payload))
	return nil
}

func writeExact(w io.Writer, p []byte) error {
	n, err := w.Write(p)
	if err != nil {
		return err
	}
	if n != len(p) {
		return io.ErrShortWrite
	}
	return nil
}
