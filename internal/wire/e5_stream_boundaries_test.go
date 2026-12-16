package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
)

// These component cases measure the real frame receiver, not space written
// by an authority spool, workspace publication, or an aggregate operation.
func e5StreamBegin(t *testing.T, kind string, n uint64, digest string) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	p := fmt.Sprintf(`{"operation":"stream_begin","kind":"%s","length":"%d","sha256":"%s"}`, kind, n, digest)
	if err := WriteFrame(&out, Frame{Type: Control, Payload: []byte(p)}); err != nil {
		t.Fatal(err)
	}
	return &out
}

type e5CountingSink uint64

func (s *e5CountingSink) Write(p []byte) (int, error) {
	*s += e5CountingSink(len(p))
	return len(p), nil
}

func TestE5LogicalStreamEnvelope(t *testing.T) {
	const cap = 1048576
	if MaxLogicalControl != cap {
		t.Fatal("1 MiB test contract changed", MaxLogicalControl)
	}
	raw := bytes.Repeat([]byte{0x5a}, cap+1)
	var emitted bytes.Buffer
	send := func(f Frame) error { return WriteFrame(&emitted, f) }
	if err := SendCommitBytes(send, "descriptor", raw[:cap]); err != nil {
		t.Fatal(err)
	}
	var sink bytes.Buffer
	got, err := ReceiveStream(&emitted, &sink, "descriptor", MaxLogicalControl)
	want := sha256.Sum256(raw[:cap])
	if err != nil || got.Length != cap || got.Digest != hex.EncodeToString(want[:]) || !bytes.Equal(sink.Bytes(), raw[:cap]) || emitted.Len() != 0 {
		t.Fatal("exact bounded stream", got, err)
	}
	emitted.Reset()
	if err := SendCommitBytes(send, "descriptor", raw); err != nil {
		t.Fatal(err)
	}
	var count e5CountingSink
	if _, err := ReceiveStream(bytes.NewReader(emitted.Bytes()), &count, "descriptor", MaxLogicalControl); !errors.Is(err, ErrProtocol) || count != 0 {
		t.Fatal("over-budget control receiver consumed payload", count, err)
	}
	// A transport descriptor larger than the logical-control budget
	// remains legal at the descriptor byte-stream boundary. This does
	// not assert that the opaque payload is a valid Commit descriptor.
	if out, err := ReadCommitBytes(&emitted, "descriptor", MaxCommitDescriptor); err != nil || !bytes.Equal(out, raw) || emitted.Len() != 0 {
		t.Fatal("larger descriptor transport", len(out), err)
	}
}

func TestE5StageStreamCapPlusOne(t *testing.T) {
	const cap = 536870912
	if MaxSpool != cap {
		t.Fatal("512 MiB test contract changed", MaxSpool)
	}
	in := e5StreamBegin(t, "content", cap+1, fmt.Sprintf("%064x", 0))
	in.WriteByte(0xa5) // Must not read a byte from a rejected body.
	var count e5CountingSink
	if _, err := ReceiveStream(in, &count, "content", MaxSpool); !errors.Is(err, ErrProtocol) || count != 0 || in.Len() != 1 {
		t.Fatal("over-budget stream consumed body or staged data", in.Len(), count, err)
	}
}

// Repeats an already framed chunk without buffering total bytes. Receiver
// still performs a real full hash and write per frame; opt in separately so
// ordinary Foundation never pays the cost of 512 MiB of fixture traffic.
type e5RepeatFrame struct {
	packet []byte
	off    int
	left   int
}

func (r *e5RepeatFrame) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.left == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.packet[r.off:])
	r.off += n
	if r.off == len(r.packet) {
		r.off = 0
		r.left--
	}
	return n, nil
}

func TestE5StageStreamCapExact(t *testing.T) {
	if os.Getenv("DOT_E5_BOUNDARY_STREAM") != "1" {
		t.Skip("opt-in 512 MiB CPU/stream boundary; no authority spool or workspace")
	}
	const cap = 536870912
	const chunk = 65536
	if MaxSpool != cap || MaxPayload != chunk {
		t.Fatal("test contract changed", MaxSpool, MaxPayload)
	}
	payload := bytes.Repeat([]byte{0x33}, chunk)
	h := sha256.New()
	for i := 0; i < cap/chunk; i++ {
		_, _ = h.Write(payload)
	}
	want := hex.EncodeToString(h.Sum(nil))
	var packet, ending bytes.Buffer
	if err := WriteFrame(&packet, Frame{Type: Bytes, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if err := WriteFrame(&ending, Frame{Type: Control, Payload: []byte(`{"operation":"stream_end"}`)}); err != nil {
		t.Fatal(err)
	}
	stream := io.MultiReader(e5StreamBegin(t, "content", cap, want), &e5RepeatFrame{packet: packet.Bytes(), left: cap / chunk}, &ending)
	var count e5CountingSink
	got, err := ReceiveStream(stream, &count, "content", MaxSpool)
	if err != nil || got.Length != cap || got.Digest != want || count != cap || RequireEOF(stream) != nil {
		t.Fatal("exact staged byte-stream component", got, count, err)
	}
}
