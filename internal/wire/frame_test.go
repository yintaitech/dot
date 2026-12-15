package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	want := []Frame{
		{Type: Hello, Payload: []byte("{}")},
		{Type: HelloAck, Payload: []byte("{}")},
		{Type: Control, Payload: []byte("{}")},
		{Type: Bytes, Payload: bytes.Repeat([]byte{0, 255}, MaxPayload/2)},
		{Type: End, Payload: []byte("{}")},
		{Type: Error, Payload: []byte("{}")},
	}
	for _, f := range want {
		if err := WriteFrame(&buf, f); err != nil {
			t.Fatal(err)
		}
	}
	r := iotest.OneByteReader(&buf)
	for _, f := range want {
		got, err := ReadFrame(r)
		if err != nil || got.Type != f.Type || !bytes.Equal(got.Payload, f.Payload) {
			t.Fatalf("frame %d mismatch: %v", f.Type, err)
		}
	}
	if _, err := ReadFrame(r); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestFrameRejectsInvalidHeaderBeforePayloadRead(t *testing.T) {
	for _, tc := range []struct {
		n uint32
		t Type
	}{
		{0, End}, {MaxPayload + 1, Bytes}, {^uint32(0), Control}, {1, 0}, {1, 7},
	} {
		var h [5]byte
		binary.BigEndian.PutUint32(h[:4], tc.n)
		h[4] = byte(tc.t)
		r := bytes.NewReader(append(h[:], 42))
		if _, err := ReadFrame(r); !errors.Is(err, ErrInvalidFrame) || r.Len() != 1 {
			t.Fatalf("invalid header %v: err=%v remaining=%d", tc, err, r.Len())
		}
	}
}

func TestFrameTruncation(t *testing.T) {
	var b bytes.Buffer
	if err := WriteFrame(&b, Frame{Type: Bytes, Payload: []byte{0, 1, 2}}); err != nil {
		t.Fatal(err)
	}
	for n := 1; n < b.Len(); n++ {
		if _, err := ReadFrame(bytes.NewReader(b.Bytes()[:n])); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("cut %d: %v", n, err)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestFrameWriteFailure(t *testing.T) {
	var b bytes.Buffer
	for _, f := range []Frame{
		{Type: End},
		{Type: 7, Payload: []byte{1}},
		{Type: Bytes, Payload: make([]byte, MaxPayload+1)},
	} {
		if err := WriteFrame(&b, f); !errors.Is(err, ErrInvalidFrame) || b.Len() != 0 {
			t.Fatalf("invalid frame wrote bytes: %v", err)
		}
	}
	if err := WriteFrame(shortWriter{}, Frame{Type: Bytes, Payload: []byte{1}}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write: %v", err)
	}
}
