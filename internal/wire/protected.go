package wire

import (
	"context"
	"io"
)

// ProtectedSender is a serial, single-response writer. Its admission callback
// must acquire and RELEASE the current scope/owner locks before returning.
// No network write happens inside that callback; no grant is cached. A
// failed admission/write or completed END or bounded commit Error permanently closes this sender.
// The adapter must close the actual transport on failure.
type ProtectedSender struct {
	ctx    context.Context
	w      io.Writer
	admit  func(context.Context) error
	closed bool
}

func NewProtectedSender(ctx context.Context, w io.Writer, admit func(context.Context) error) *ProtectedSender {
	return &ProtectedSender{ctx: ctx, w: w, admit: admit}
}

func (s *ProtectedSender) Send(f Frame) error {
	if s.closed {
		return ErrProtocol
	}
	if s.ctx == nil || s.w == nil || s.admit == nil ||
		(f.Type != Control && f.Type != Bytes && f.Type != End &&
			!(f.Type == Error && string(f.Payload) == commitBindingMismatchPayload)) ||
		len(f.Payload) > MaxPayload || !valid(f.Type, uint32(len(f.Payload))) {
		s.closed = true
		return ErrProtocol
	}
	if err := s.ctx.Err(); err != nil {
		s.closed = true
		return err
	}
	if err := s.admit(s.ctx); err != nil {
		s.closed = true
		return err
	}
	if err := s.ctx.Err(); err != nil {
		s.closed = true
		return err
	}
	if err := WriteFrame(s.w, f); err != nil {
		s.closed = true
		return err
	}
	if f.Type == End || f.Type == Error {
		s.closed = true
	}
	return nil
}
